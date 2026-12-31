import math
import platform
import subprocess
import threading


def number(value):
    try:
        return value if isinstance(value, (int, float)) and not isinstance(value, bool) and math.isfinite(value) and value >= 0 else None
    except OverflowError:
        return None


def rate(count, duration, scale):
    return number(count / duration * scale) if count is not None and duration else None


def fingerprint():
    return {"os": platform.system(), "arch": platform.machine(), "chip": None,
            "ram_bytes": None, "unified_memory_bytes": None,
            "unavailable_reason": "hardware probe is supplied by the hardware module hook"}


def response_metrics(response, wall_time_s):
    usage = response.get("usage") if isinstance(response.get("usage"), dict) else {}
    prompt = number(usage.get("prompt_tokens"))
    completion = number(usage.get("completion_tokens"))
    timings = response.get("timings") if isinstance(response.get("timings"), dict) else {}
    prefill_ms = number(timings.get("prompt_ms"))
    decode_ms = number(timings.get("predicted_ms"))
    prefill_n = number(timings.get("prompt_n"))
    decode_n = number(timings.get("predicted_n"))
    prefill = rate(prefill_n, prefill_ms, 1000)
    decode = rate(decode_n, decode_ms, 1000)
    native_prompt_n = number(response.get("prompt_eval_count"))
    native_prompt_ns = number(response.get("prompt_eval_duration"))
    native_decode_n = number(response.get("eval_count"))
    native_decode_ns = number(response.get("eval_duration"))
    if prefill is None and native_prompt_n is not None and native_prompt_ns:
        prefill = rate(native_prompt_n, native_prompt_ns, 1_000_000_000)
    if decode is None and native_decode_n is not None and native_decode_ns:
        decode = rate(native_decode_n, native_decode_ns, 1_000_000_000)
    prompt = prompt if prompt is not None else native_prompt_n
    completion = completion if completion is not None else native_decode_n
    return {
        "wall_time_s": wall_time_s, "ttft_s": None,
        "prompt_tokens": prompt, "completion_tokens": completion,
        "prefill_tokens_per_s": prefill, "decode_tokens_per_s": decode,
        "reasons": {
            "ttft_s": "nonstreaming request",
            "prompt_tokens": None if prompt is not None else "runtime did not return a valid token count",
            "completion_tokens": None if completion is not None else "runtime did not return a valid token count",
            "prefill_tokens_per_s": None if prefill is not None else "runtime did not return matching prompt counts and positive duration",
            "decode_tokens_per_s": None if decode is not None else "runtime did not return matching decode counts and positive duration",
        },
    }


class RuntimeMemory:
    def __init__(self, pid=None):
        self.pid = pid
        self.peak = None
        self.stop = threading.Event()
        self.thread = None

    def sample(self):
        try:
            result = subprocess.run(["ps", "-o", "rss=", "-p", str(self.pid)],
                                    capture_output=True, text=True, timeout=1, check=True)
            rss = int(result.stdout.strip()) * 1024
            self.peak = max(self.peak or 0, rss)
        except (OSError, ValueError, subprocess.SubprocessError):
            pass

    def poll(self):
        while not self.stop.wait(0.05):
            self.sample()

    def __enter__(self):
        if self.pid is not None:
            self.sample()
            self.thread = threading.Thread(target=self.poll, daemon=True)
            self.thread.start()
        return self

    def __exit__(self, *args):
        self.stop.set()
        if self.thread:
            self.thread.join()
            self.sample()

    def record(self):
        return {"runtime_peak_rss_bytes": self.peak, "source": "ps sampled RSS" if self.peak is not None else None,
                "reason": "50 ms sampling can miss peaks; excludes child processes and GPU allocations"
                if self.peak is not None else "no runtime PID supplied or process RSS unavailable"}
