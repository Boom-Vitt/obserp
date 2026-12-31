import hashlib
import hmac
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from bridge import Bridge, DeviceSignal, Ingest, MockDriver, local_url, private_config


class FakeIngest:
    config = {'device_id': '00000000-0000-4000-8000-000000000001'}
    def __init__(self):
        self.events = []
    def send(self, event, audio=None):
        self.events.append((event, audio))
        return {'accepted': True}


class FakeRecorder:
    process = None
    path = None
    def __init__(self):
        self.started = 0
        self.stopped = 0
    def start(self):
        self.started += 1
        self.process = True
    def stop(self):
        self.stopped += 1
        self.process = None
        return None


class BridgeTests(unittest.TestCase):
    def test_no_cloud_or_url_credentials(self):
        for url in ('https://example.com', 'http://8.8.8.8', 'http://user:secret@127.0.0.1', 'http://127.0.0.1/path', 'http://127.0.0.1?token=bad'):
            with self.assertRaises(ValueError):
                local_url(url)
        self.assertEqual(local_url('http://127.0.0.1:3100'), 'http://127.0.0.1:3100/api/telesale/ingest')
        self.assertEqual(local_url('https://192.168.1.10'), 'https://192.168.1.10/api/telesale/ingest')

    def test_mock_hook_never_records_before_consent(self):
        ingest, recorder = FakeIngest(), FakeRecorder()
        driver = MockDriver([DeviceSignal('ringing', '021234567'), DeviceSignal('off_hook', '021234567'), DeviceSignal('on_hook', '021234567')])
        bridge = Bridge(ingest, recorder, driver)
        while (event := driver.next()) is not None:
            bridge.device_signal(event)
        self.assertEqual(recorder.started, 0)
        self.assertEqual([row[0]['kind'] for row in ingest.events], ['ringing', 'off_hook', 'on_hook'])
        self.assertEqual(len({row[0]['call_id'] for row in ingest.events}), 1)

    def test_manual_commands_are_idempotent_and_consent_bound(self):
        ingest, recorder = FakeIngest(), FakeRecorder()
        bridge = Bridge(ingest, recorder, MockDriver([]))
        cmd = {'id': 'cmd1', 'call_id': 'call1', 'command': 'record', 'consent': 'pending', 'number': '+6621234567', 'direction': 'outgoing', 'started_at': '2026-11-11T00:00:00Z'}
        with self.assertRaises(ValueError):
            bridge.command(cmd)
        cmd['consent'] = 'given'
        bridge.command(cmd)
        bridge.command(cmd)
        self.assertEqual(recorder.started, 1)
        bridge.device_signal(DeviceSignal('on_hook', '021234567', 'outgoing'))
        self.assertEqual(recorder.stopped, 1)

    def test_hook_driver_arms_after_consent_and_starts_on_off_hook(self):
        ingest, recorder = FakeIngest(), FakeRecorder()
        bridge = Bridge(ingest, recorder, MockDriver([]), automatic_hooks=True)
        bridge.device_signal(DeviceSignal('ringing', '021234567'))
        call_id = bridge.call['call_id']
        bridge.device_signal(DeviceSignal('ringing', '021234567'))
        self.assertEqual(bridge.call['call_id'], call_id)
        bridge.command({'id': 'arm1', 'call_id': call_id, 'command': 'record', 'consent': 'given', 'number': '+6621234567', 'direction': 'incoming', 'started_at': '2026-11-11T00:00:00Z'})
        self.assertEqual(recorder.started, 0)
        bridge.device_signal(DeviceSignal('off_hook', '021234567'))
        self.assertEqual(recorder.started, 1)
        bridge.device_signal(DeviceSignal('on_hook', '021234567'))
        self.assertEqual(recorder.stopped, 1)

    def test_on_hook_stops_capture_when_ingest_fails(self):
        ingest, recorder = FakeIngest(), FakeRecorder()
        bridge = Bridge(ingest, recorder, MockDriver([]))
        bridge.call = {'call_id': 'call1', 'consent': 'given', 'number': '021234567', 'direction': 'incoming', 'started_at': '2026-11-11T00:00:00Z'}
        recorder.start()
        with patch.object(ingest, 'send', side_effect=ValueError('offline')):
            with self.assertRaises(ValueError):
                bridge.device_signal(DeviceSignal('on_hook', '021234567'))
        self.assertIsNone(recorder.process)
        self.assertEqual(recorder.stopped, 1)
        self.assertIsNone(bridge.call)
        bridge.command({'id': 'old1', 'call_id': 'call1', 'command': 'record', 'consent': 'given'})
        self.assertEqual(recorder.started, 1)

    def test_late_record_cannot_override_a_later_stop(self):
        ingest, recorder = FakeIngest(), FakeRecorder()
        bridge = Bridge(ingest, recorder, MockDriver([]))
        bridge.command({'id': 'stop1', 'call_id': 'call1', 'command': 'stop', 'consent': 'declined', 'created_at': '2026-11-11T00:01:00Z'})
        bridge.command({'id': 'old1', 'call_id': 'call1', 'command': 'record', 'consent': 'given', 'created_at': '2026-11-11T00:00:00Z'})
        self.assertEqual(recorder.started, 0)

    def test_declined_stop_never_uploads_audio(self):
        ingest, recorder = FakeIngest(), FakeRecorder()
        bridge = Bridge(ingest, recorder, MockDriver([]))
        bridge.call = {'call_id': 'call1', 'consent': 'given'}
        bridge.command({'id': 'stop1', 'call_id': 'call1', 'command': 'stop', 'consent': 'declined'})
        self.assertEqual(ingest.events, [])
        self.assertIsNone(bridge.call)

    def test_hmac_covers_exact_request_body_timestamp_and_nonce(self):
        config = {'url': 'http://127.0.0.1:3100', 'device_id': '00000000-0000-4000-8000-000000000001', 'secret': 'a' * 43}
        client = Ingest(config)
        class Response:
            def __enter__(self): return io.BytesIO(b'{"accepted":true}')
            def __exit__(self, *args): pass
        with patch.object(client.opener, 'open', return_value=Response()) as request:
            client.send({'kind': 'poll'})
        sent = request.call_args.args[0]
        stamp = sent.get_header('X-telesale-timestamp')
        nonce = sent.get_header('X-telesale-nonce')
        expected = hmac.new(hashlib.sha256(config['secret'].encode()).digest(), (stamp+'\n'+nonce+'\n').encode()+sent.data, hashlib.sha256).hexdigest()
        self.assertEqual(sent.get_header('X-telesale-signature'), expected)
        self.assertEqual(sent.get_header('Authorization'), 'Bearer '+config['device_id']+'.'+config['secret'])

    def test_private_configuration_rejects_broad_permissions(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root) / 'device.json'
            path.write_text(json.dumps({'url': 'http://127.0.0.1:3100', 'device_id': '00000000-0000-4000-8000-000000000001', 'secret': 'a' * 43}))
            os.chmod(path, 0o644)
            with self.assertRaises(ValueError): private_config(path)
            os.chmod(path, 0o600)
            self.assertEqual(private_config(path)['device_id'], '00000000-0000-4000-8000-000000000001')
            linked = Path(root) / 'symlink.json'
            linked.symlink_to(path)
            with self.assertRaises(ValueError): private_config(linked)


if __name__ == '__main__':
    unittest.main()
