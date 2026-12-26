"""Host test for pcmfill: real data must pass unchanged and in order; silence only
appears in gaps, in whole frames. Usage: python3 test_pcmfill.py ./pcmfill-amd64"""
import os
import subprocess
import sys
import tempfile
import time

BIN = sys.argv[1]
out = tempfile.mktemp()
env = dict(os.environ, PCMFILL_START_MS="40", PCMFILL_LOW_MS="20", PCMFILL_TARGET_MS="50")
p = subprocess.Popen([BIN, "sh", "-c", f"cat > {out}"], stdin=subprocess.PIPE, stderr=subprocess.PIPE, env=env)

BPS = 192000
chunk = 3840  # 20 ms
real = bytearray()
for i in range(50):  # 1 s of audio in 20 ms chunks, paced in real time, with two gaps
    data = bytes([(i * 7 + j) % 251 + 1 for j in range(chunk)])  # never zero
    p.stdin.write(data)
    p.stdin.flush()
    real += data
    time.sleep(0.02)
    if i in (10, 30):
        time.sleep(0.15)  # 150 ms stall -> should be filled
# odd-sized write to test frame alignment
odd = bytes([9] * 1001)
p.stdin.write(odd); p.stdin.flush(); real += odd
time.sleep(0.12)  # stall while misaligned: must NOT fill
p.stdin.write(bytes([9] * 3)); real += bytes([9] * 3)
p.stdin.close()
err = p.stderr.read().decode()
p.wait()

got = open(out, "rb").read()
stripped = got.replace(b"\x00\x00\x00\x00", b"")  # real data has no zero bytes
zeros = len(got) - len(real)
print("rc", p.returncode, "| stderr:", err.strip())
print("real bytes", len(real), "| out bytes", len(got), "| silence ms", zeros * 1000 // BPS)
print("real data intact & ordered:", stripped == bytes(real))
print("silence in whole frames:", zeros % 4 == 0)
idx = got.find(bytes([9] * 1001))
tail = got[idx:]
print("no silence inside misaligned stretch:", b"\x00" not in tail)
os.unlink(out)
