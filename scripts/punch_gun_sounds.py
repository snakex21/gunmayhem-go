"""Builds the punchy, unsuppressed developed SMG / auto-rifle reports.

Play-test v0.17: the Annihilator, M3 Grease Gun, Type 100, SMG 08/18 and the
other early automatics shared dev_auto_rifle.wav, a 60 ms click at 0.36 peak
(about 20 dB under the source SMG reports) that sounded suppressed. This
script layers the CC0 transient of that recording with synthesized body,
low thump and room tail, saturates it like the source bank and writes
22050 Hz stereo PCM16 WAVs into assets/custom/sounds:

  dev_smg_45.wav     .45 ACP class (Annihilator, M3 Grease Gun): low, heavy
  dev_smg_9mm.wav    9 mm / 8 mm class (MP 18, MP 28, Erma EMP, Automatico,
                     Hellriegel, UMP9, Type 100, SMG 08/18): tighter, brighter
  dev_rifle_auto.wav automatic rifle class (Fedorov, G11, Ribeyrolles and the
                     added assault rifles that used dev_firearm.wav)

Inputs (both CC0, kept in assets/custom/sounds): dev_auto_rifle.wav
("Random gunfire SFX" by iamoneabe) and dev_firearm.wav ("Basic Sound
Effects" by n4). Everything else is generated here from a fixed seed, so the
output is reproducible: python scripts/punch_gun_sounds.py
"""

import os

import numpy as np
from scipy import signal
from scipy.io import wavfile

SR = 22050
ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "assets", "custom", "sounds")


def load(name):
    sr, x = wavfile.read(os.path.join(ROOT, name))
    assert sr == SR, (name, sr)
    x = x.astype(np.float64) / 32768
    if x.ndim > 1:
        x = x.mean(axis=1)
    return x


def onset(x, frac=0.12):
    return int(np.argmax(np.abs(x) > np.abs(x).max() * frac))


def band(x, lo, hi, order=2):
    if lo <= 0:
        sos = signal.butter(order, hi, "lowpass", fs=SR, output="sos")
    elif hi >= SR / 2:
        sos = signal.butter(order, lo, "highpass", fs=SR, output="sos")
    else:
        sos = signal.butter(order, [lo, hi], "bandpass", fs=SR, output="sos")
    return signal.sosfilt(sos, x)


def env(n, attack, tau):
    t = np.arange(n) / SR
    a = np.clip(t / max(attack, 1e-4), 0, 1)
    return a * np.exp(-t / tau)


def report(seed, dur, crack_src, crack_hp, crack_gain, body_band, body_tau, body_gain,
           thump_hz, thump_tau, thump_gain, tail_lp, tail_tau, tail_gain, drive, rms_db):
    rng = np.random.default_rng(seed)
    n = int(dur * SR)
    out = np.zeros(n)
    # Crack: the recorded transient, high-passed, first 50 ms.
    c = crack_src[onset(crack_src):][: int(0.05 * SR)]
    c = band(c / np.abs(c).max(), crack_hp, SR / 2)
    c *= env(len(c), 0.0005, 0.018)
    out[: len(c)] += crack_gain * c / max(np.abs(c).max(), 1e-9)
    # Body: band-passed noise burst (the muzzle blast).
    b = band(rng.standard_normal(n), body_band[0], body_band[1], 2)
    out += body_gain * b / np.abs(b).max() * env(n, 0.0008, body_tau)
    # Thump: a falling sine (the low pressure punch).
    t = np.arange(n) / SR
    f0, f1 = thump_hz
    phase = 2 * np.pi * (f1 * t + (f0 - f1) * thump_tau * (1 - np.exp(-t / thump_tau)))
    out += thump_gain * np.sin(phase) * env(n, 0.001, thump_tau)
    # Tail: low-passed noise, the room.
    r = band(rng.standard_normal(n), 0, tail_lp, 2)
    out += tail_gain * r / np.abs(r).max() * env(n, 0.004, tail_tau)
    # Saturate like the (clipped) source bank, then set the loudness of the
    # first 150 ms and keep the peak under full scale.
    out = np.tanh(drive * out) / np.tanh(drive)
    head = out[: int(0.15 * SR)]
    out *= 10 ** (rms_db / 20) / np.sqrt((head ** 2).mean())
    out /= max(1.0, np.abs(out).max() / 0.97)
    fade = int(0.04 * SR)
    out[-fade:] *= np.linspace(1, 0, fade)
    return out


def write(name, x):
    pcm = np.round(np.clip(x, -1, 1) * 32767).astype(np.int16)
    wavfile.write(os.path.join(ROOT, name), SR, np.stack([pcm, pcm], axis=1))
    print(f"{name}: {len(x) / SR:.2f} s")


def main():
    gunfire = load("dev_auto_rifle.wav")
    firearm = load("dev_firearm.wav")
    # Loudness target -11 dB RMS over the first 150 ms: these files play on the
    # full-volume path (gain 1), the source SMG reports (about -4 dB RMS) on the
    # half-volume path, so both land at about the same level in a match.
    write("dev_smg_45.wav", report(45, 0.42, gunfire, 1200, 0.9, (150, 4500), 0.045, 1.0,
                                   (150, 52), 0.04, 0.42, 2600, 0.13, 0.30, 2.6, -11.0))
    write("dev_smg_9mm.wav", report(9, 0.36, gunfire, 1800, 0.9, (250, 5500), 0.032, 1.0,
                                    (190, 70), 0.03, 0.34, 3200, 0.10, 0.26, 2.4, -11.0))
    write("dev_rifle_auto.wav", report(556, 0.46, firearm, 2200, 0.85, (220, 6000), 0.05, 1.0,
                                       (170, 60), 0.035, 0.42, 3400, 0.15, 0.32, 2.8, -11.0))


if __name__ == "__main__":
    main()
