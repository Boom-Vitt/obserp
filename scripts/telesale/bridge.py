#!/usr/bin/env python3
"""obserp landline recorder. Outbound HTTP only; no listening socket."""
from __future__ import annotations
import argparse
import hashlib
import hmac
import ipaddress
import json
import os
from pathlib import Path
import queue
import signal
import stat
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Protocol

MAX_BYTES = 128 * 1024 * 1024
MAX_SECONDS = 14400


def instant() -> str:
    return datetime.now(timezone.utc).isoformat().replace('+00:00', 'Z')


def local_url(raw: str) -> str:
    url = urllib.parse.urlsplit(raw)
    if url.username or url.password or url.query or url.fragment or url.path not in ('', '/'):
        raise ValueError('Use an ERP origin without credentials, path, query or fragment.')
    try:
        private = url.hostname == 'localhost' or ipaddress.ip_address(url.hostname or '').is_private
    except ValueError:
        private = False
    if not private or url.scheme not in ('http', 'https'):
        raise ValueError('Use a local or private LAN ERP address.')
    return raw.rstrip('/') + '/api/telesale/ingest'


def private_config(path: Path) -> dict:
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077 or info.st_nlink != 1 or info.st_uid != os.getuid():
        raise ValueError('Configuration must be an owned regular file with mode 0600.')
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    with os.fdopen(fd) as stream:
        config = json.load(stream)
    uuid.UUID(config['device_id'])
    if len(config['secret']) != 43 or not all(c.isalnum() or c in '_-' for c in config['secret']):
        raise ValueError('Invalid device secret.')
    local_url(config['url'])
    return config


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise ValueError('Recorder redirects are not allowed.')


class Ingest:
    def __init__(self, config: dict):
        self.config = config
        self.url = local_url(config['url'])
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())

    def send(self, metadata: dict, audio: Path | None = None) -> dict:
        metadata = dict(metadata)
        if audio:
            size = audio.stat().st_size
            if not 0 < size <= MAX_BYTES:
                raise ValueError('Audio must be between 1 byte and 128 MiB.')
            boundary = 'bbn-' + uuid.uuid4().hex
            body = (f'--{boundary}\r\nContent-Disposition: form-data; name="metadata"\r\n\r\n'.encode()
                    + json.dumps(metadata, separators=(',', ':')).encode()
                    + f'\r\n--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="call.wav"\r\nContent-Type: application/octet-stream\r\n\r\n'.encode()
                    + audio.read_bytes() + f'\r\n--{boundary}--\r\n'.encode())
            content_type = 'multipart/form-data; boundary=' + boundary
        else:
            body = json.dumps(metadata, separators=(',', ':')).encode()
            content_type = 'application/json'
        stamp, nonce = str(int(time.time())), str(uuid.uuid4())
        key = hashlib.sha256(self.config['secret'].encode()).digest()
        signature = hmac.new(key, (stamp + '\n' + nonce + '\n').encode() + body, hashlib.sha256).hexdigest()
        request = urllib.request.Request(self.url, body, {
            'Content-Type': content_type,
            'Authorization': 'Bearer ' + self.config['device_id'] + '.' + self.config['secret'],
            'X-Telesale-Timestamp': stamp,
            'X-Telesale-Nonce': nonce,
            'X-Telesale-Signature': signature,
        }, method='POST')
        with self.opener.open(request, timeout=45) as response:
            return json.load(response)


@dataclass(frozen=True)
class DeviceSignal:
    kind: str
    number: str
    direction: str = 'incoming'


class SignalDriver(Protocol):
    def next(self, timeout: float) -> DeviceSignal | None: ...


class ManualDriver:
    """Adapter boundary for hardware HID/serial decoding into bounded JSON lines."""
    def __init__(self, stream=sys.stdin):
        self.events: queue.Queue[DeviceSignal] = queue.Queue(maxsize=100)
        self.stream = stream
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        while True:
            line = self.stream.readline(1025)
            if not line:
                return
            try:
                if len(line) > 1024:
                    raise ValueError('Signal is too long.')
                data = json.loads(line)
                event = DeviceSignal(data['kind'], data['number'], data.get('direction', 'incoming'))
                if event.kind not in ('ringing', 'off_hook', 'on_hook') or event.direction not in ('incoming', 'outgoing') or not isinstance(event.number, str) or len(event.number) > 40:
                    raise ValueError('Invalid signal.')
                self.events.put_nowait(event)
            except (ValueError, KeyError, TypeError, queue.Full):
                print('Ignored invalid device signal.', file=sys.stderr)

    def next(self, timeout: float = 0.1) -> DeviceSignal | None:
        try:
            return self.events.get(timeout=timeout)
        except queue.Empty:
            return None


class MockDriver:
    def __init__(self, events: list[DeviceSignal]):
        self.events = iter(events)

    def next(self, timeout: float = 0) -> DeviceSignal | None:
        return next(self.events, None)


class Recorder:
    def __init__(self, input_device: str, directory: Path, executable='/opt/homebrew/bin/ffmpeg'):
        self.input_device, self.directory, self.executable = input_device, directory, executable
        self.process: subprocess.Popen | None = None
        self.path: Path | None = None
        self.started_at: str | None = None

    def start(self):
        if self.process:
            return
        self.path = self.directory / (str(uuid.uuid4()) + '.wav')
        self.started_at = instant()
        # Capture stops at the first time or byte limit.
        args = [self.executable, '-hide_banner', '-loglevel', 'error', '-nostdin', '-f', 'avfoundation', '-i', ':' + self.input_device, '-vn', '-ac', '1', '-ar', '16000', '-c:a', 'pcm_s16le', '-t', str(MAX_SECONDS), '-fs', str(MAX_BYTES - 4096), '-n', str(self.path)]
        self.process = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    def stop(self) -> tuple[Path, str, str] | None:
        if not self.process:
            return None
        process, self.process = self.process, None
        if process.poll() is None:
            process.send_signal(signal.SIGINT)
        try:
            code = process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()
            raise RuntimeError('Recorder did not stop. Audio retained for inspection.')
        if code not in (0, 255) or not self.path or not self.path.exists() or self.path.stat().st_size < 44:
            raise RuntimeError('Audio input unavailable. Check device and microphone permission.')
        os.chmod(self.path, 0o600)
        return self.path, self.started_at or instant(), instant()


class Bridge:
    def __init__(self, ingest: Ingest, recorder: Recorder, driver: SignalDriver, automatic_hooks=False):
        self.ingest, self.recorder, self.driver = ingest, recorder, driver
        self.call: dict | None = None
        self.seen: dict[str, float] = {}
        self.closed: set[str] = set()
        self.stopped_at: dict[str, float] = {}
        self.connected = False
        self.automatic_hooks = automatic_hooks

    def device_signal(self, event: DeviceSignal):
        if not self.call:
            self.call = {'number': event.number, 'direction': event.direction, 'started_at': instant(), 'call_id': str(uuid.uuid4()), 'consent': 'pending'}
        # Hook signals belong to the selected physical input; the desk normalizes caller numbers.
        self.connected = event.kind == 'off_hook' or (self.connected and event.kind != 'on_hook')
        metadata = {**self.call, 'kind': event.kind, 'source': 'usb', 'device_id': self.ingest.config['device_id'], **({'ended_at': instant()} if event.kind == 'on_hook' else {})}
        if event.kind == 'on_hook':
            self.closed.add(self.call['call_id'])
            try:
                self.finish()
            finally:
                self.call = None
                self.ingest.send(metadata)
            return
        if event.kind == 'off_hook' and self.call['consent'] == 'given':
            self.recorder.start()
        self.ingest.send(metadata)

    def command(self, command: dict):
        self.seen = {key: at for key, at in self.seen.items() if time.time() - at < 120}
        if command['id'] in self.seen:
            return
        created = datetime.fromisoformat(command['created_at'].replace('Z', '+00:00')).timestamp() if command.get('created_at') else 0
        if command['command'] == 'record':
            if command['call_id'] in self.closed or created <= self.stopped_at.get(command['call_id'], -1):
                return
            if command.get('consent') != 'given':
                raise ValueError('Recording requires consent.')
            if self.recorder.process and self.call and command['call_id'] != self.call['call_id']:
                raise ValueError('Stop the active recorder before changing calls.')
            self.call = {key: command[key] for key in ('number', 'direction', 'started_at', 'call_id', 'consent')}
            if not self.automatic_hooks or self.connected:
                self.recorder.start()
        elif command['command'] == 'stop':
            self.stopped_at[command['call_id']] = max(created, self.stopped_at.get(command['call_id'], -1))
            if self.call and command['call_id'] != self.call['call_id']:
                raise ValueError('Stop command does not match the active call.')
            if command.get('consent') == 'declined':
                self.recorder.stop()
                if self.recorder.path:
                    self.recorder.path.unlink(missing_ok=True)
                self.call = None
            else:
                self.finish()
        else:
            raise ValueError('Unknown recorder command.')
        self.seen[command['id']] = time.time()

    def finish(self):
        stopped = self.recorder.stop()
        if stopped and self.call and self.call['consent'] == 'given':
            audio, started, ended = stopped
            metadata = {**self.call, 'started_at': started, 'ended_at': ended, 'kind': 'recording', 'source': 'usb', 'device_id': self.ingest.config['device_id']}
            # Keep private retry metadata beside audio until the server acknowledges staging.
            sidecar = audio.with_suffix('.json')
            sidecar.write_text(json.dumps(metadata))
            os.chmod(sidecar, 0o600)
            self.ingest.send(metadata, audio)
            audio.unlink()
            sidecar.unlink()

    def run(self):
        while True:
            try:
                event = self.driver.next(0.2)
                if event:
                    self.device_signal(event)
                commands = self.ingest.send({'kind': 'poll'}).get('commands', [])
                for command in commands:
                    self.command(command)
                if self.recorder.process and self.recorder.process.poll() is not None:
                    self.finish()
            except urllib.error.HTTPError as error:
                if error.code in (401, 403):
                    try:
                        self.finish()
                    except (urllib.error.URLError, ValueError, RuntimeError):
                        pass
                    if self.call:
                        self.call['consent'] = 'pending'
                print('Recorder authorization or request failed; private audio is retained.', file=sys.stderr)
            except (urllib.error.URLError, ValueError, RuntimeError):
                # No request body, token, caller number or raw server response reaches logs.
                print('Recorder request failed. Verify local ERP access and device authorization; retained audio can be retried.', file=sys.stderr)
            time.sleep(2)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config', type=Path)
    parser.add_argument('--list-inputs', action='store_true')
    parser.add_argument('--signals', type=Path, help='Device-specific HID/serial adapter JSON-lines output file or FIFO.')
    parser.add_argument('--retry', type=Path, help='Retained audio path with a matching .json metadata sidecar.')
    parser.add_argument('--spool', type=Path, help='Existing private directory for retryable audio.')
    args = parser.parse_args()
    os.umask(0o077)
    if args.list_inputs:
        subprocess.run(['/opt/homebrew/bin/ffmpeg', '-hide_banner', '-f', 'avfoundation', '-list_devices', 'true', '-i', ''], check=False)
        return
    if not args.config:
        parser.error('--config is required')
    config = private_config(args.config)
    ingest = Ingest(config)
    if args.retry:
        metadata = json.loads(args.retry.with_suffix('.json').read_text())
        ingest.send(metadata, args.retry)
        args.retry.unlink()
        args.retry.with_suffix('.json').unlink()
        print('Retained audio accepted.')
        return
    spool = args.spool or args.config.parent / 'telesale-audio'
    spool.mkdir(mode=0o700, exist_ok=True)
    info = spool.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_mode & 0o077 or info.st_uid != os.getuid():
        raise ValueError('Audio spool must be an owned private directory.')
    stream = args.signals.open() if args.signals else sys.stdin
    bridge = Bridge(ingest, Recorder(str(config['input']), spool), ManualDriver(stream), automatic_hooks=bool(config.get('hook_signals', bool(args.signals))))
    try:
        bridge.run()
    except KeyboardInterrupt:
        print('Recorder stopped.')
    finally:
        bridge.finish()


if __name__ == '__main__':
    try:
        main()
    except (ValueError, RuntimeError, OSError, urllib.error.URLError):
        print('Recorder stopped with a configuration, device or ingest error. Private audio is retained for inspection.', file=sys.stderr)
        sys.exit(1)
