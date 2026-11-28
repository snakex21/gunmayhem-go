"""Builds the punchy, unsuppressed reports of the added firearms.

Play-test v0.17: the early automatics shared a 60 ms click at 0.36 peak
(about 20 dB under the source SMG reports) that sounded suppressed, the added
pistols and rifles a 0.18-peak shot, and the historical pistol / shotgun
reports were low-passed and started 160-195 ms late. This script builds every
added-firearm report from the recordings in scripts/sound_sources (see
assets/custom/sounds/LICENSES.txt for each source, author and licence) plus
synthesized layers (noise body, low thump, room tail; fixed seeds), saturates
it like the source bank, sets its loudness and writes 22050 Hz stereo PCM16
WAVs into assets/custom/sounds. Every report starts within 1 ms of its
transient. Reproducible: python scripts/punch_gun_sounds.py

  dev_smg_45.wav           .45 ACP SMGs (Annihilator, M3 Grease Gun)
  dev_smg_9mm.wav          9 mm / 8 mm SMGs (MP 18, MP 28, Erma EMP, ...)
  dev_rifle_auto.wav       automatic / assault rifles
  dev_pistol_9mm.wav       added 9 mm-class pistols
  dev_pistol_45.wav        H&K USP .45, Mark 23
  dev_pistol_magnum.wav    S&W Model 29, Mateba 6 Unica
  dev_historical_pistol.wav / dev_historical_shotgun.wav
                           the CC BY 3.0 recordings, onset-trimmed, with a
                           crack and body added
  dev_historical_lmg.wav   the CC BY 4.0 recording, onset-trimmed, crack added
  dev_historical_rifle.wav / dev_sks.wav / dev_musket.wav
                           onset-trimmed only
"""

import os

import numpy as np
from scipy import signal
from scipy.io import wavfile

SR = 22050
HERE = os.path.dirname(os.path.abspath(__file__))
SRC = os.path.join(HERE, "sound_sources")
OUT = os.path.join(HERE, "..", "assets", "custom", "sounds")

# Loudness target over the first 150 ms. These files play on the developed
# full-volume path at gain 1, the source reports (about -4 dB RMS) on the
# half-volume path, so -11 dB lands both at about -11 dB in a match.
TARGET_DB = -11.0


def load(name):
    sr, x = wavfile.read(os.path.join(SRC, name))
    assert sr == SR, (name, sr)
    x = x.astype(np.float64) / 32768
    if x.ndim > 1:
        x = x.mean(axis=1)
    return x


def onset(x, frac=0.25, win=0.002):
    """First sample of the shot: where the 2 ms energy first reaches frac of
    its maximum (a low lead-in rumble does not count), backed off 1 ms."""
    w = max(1, int(win * SR))
    e = np.convolve(x * x, np.ones(w) / w, mode="same")
    i = int(np.argmax(e >= e.max() * frac))
    return max(0, i - int(0.001 * SR))


def from_onset(x, frac=0.25):
    return x[onset(x, frac):]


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


def norm(x):
    return x / max(np.abs(x).max(), 1e-9)


def place(out, x, gain):
    n = min(len(out), len(x))
    out[:n] += gain * x[:n]


def finish(out, drive, rms_db=TARGET_DB):
    """Saturate like the (clipped) source bank, set the loudness of the
    first 150 ms, keep the peak under full scale, fade out."""
    out = np.tanh(drive * out) / np.tanh(drive)
    head = out[: int(0.15 * SR)]
    out = out * 10 ** (rms_db / 20) / np.sqrt((head ** 2).mean())
    out /= max(1.0, np.abs(out).max() / 0.97)
    fade = int(0.04 * SR)
    out[-fade:] *= np.linspace(1, 0, fade)
    return out


def report(seed, dur, layers, body_band, body_tau, body_gain, thump_hz, thump_tau, thump_gain,
           tail_lp, tail_tau, tail_gain, drive):
    """layers: recorded parts (signal from its onset, hp, lp, decay tau, gain)."""
    rng = np.random.default_rng(seed)
    n = int(dur * SR)
    out = np.zeros(n)
    for x, hp, lp, tau, gain in layers:
        x = from_onset(x)[:n]
        if hp > 0 or lp < SR / 2:
            x = band(x, hp, lp)
        x = norm(x) * env(len(x), 0.0003, tau)
        place(out, norm(x), gain)
    if body_gain:
        b = band(rng.standard_normal(n), body_band[0], body_band[1])
        out += body_gain * norm(b) * env(n, 0.0008, body_tau)
    if thump_gain:
        t = np.arange(n) / SR
        f0, f1 = thump_hz
        phase = 2 * np.pi * (f1 * t + (f0 - f1) * thump_tau * (1 - np.exp(-t / thump_tau)))
        out += thump_gain * np.sin(phase) * env(n, 0.001, thump_tau)
    if tail_gain:
        r = band(rng.standard_normal(n), 0, tail_lp)
        out += tail_gain * norm(r) * env(n, 0.004, tail_tau)
    return finish(out, drive)


def trimmed(x, frac=0.25, dur=None):
    """Onset-trimmed recording, level and character unchanged."""
    x = from_onset(x, frac)
    if dur:
        x = x[: int(dur * SR)].copy()
    fade = int(0.03 * SR)
    x[-fade:] *= np.linspace(1, 0, fade)
    x[: int(0.0005 * SR)] *= np.linspace(0, 1, int(0.0005 * SR))
    return x


def write(name, x):
    pcm = np.round(np.clip(x, -1, 1) * 32767).astype(np.int16)
    wavfile.write(os.path.join(OUT, name), SR, np.stack([pcm, pcm], axis=1))
    print(f"{name}: {len(x) / SR:.2f} s")


def main():
    gunfire = load("gunfire_iamoneabe.wav")  # CC0
    gunshot = load("gunshot_n4.wav")  # CC0
    thompson = load("fs258198_thompson_wadaltmon.wav")  # CC0
    smgshoot = load("fs249779_smgshoot2_tehlordoswag420.wav")  # CC0, first shot
    # The pistol recording has a lead-in rumble with its own peaks: cut at
    # 60 % of the shot energy.
    hist_pistol = from_onset(load("historical_pistol_src.wav"), 0.6)  # CC BY 3.0
    hist_shotgun = load("historical_shotgun_src.wav")  # CC BY 3.0

    # SMGs: the Thompson crack over the smgshoot2 shot (.45: more of the
    # cinematic body and a lower thump; 9 mm: tighter).
    write("dev_smg_45.wav", report(45, 0.42, [(thompson, 600, SR / 2, 0.06, 1.0), (smgshoot, 80, 6000, 0.08, 0.55)],
                                   (150, 4500), 0.04, 0.35, (150, 52), 0.04, 0.35, 2600, 0.12, 0.22, 2.4))
    write("dev_smg_9mm.wav", report(9, 0.36, [(thompson, 1200, SR / 2, 0.04, 0.9), (smgshoot, 150, 7000, 0.05, 0.6),
                                              (gunfire, 1800, SR / 2, 0.018, 0.4)],
                                    (250, 5500), 0.03, 0.3, (190, 70), 0.03, 0.25, 3200, 0.10, 0.2, 2.3))
    write("dev_rifle_auto.wav", report(556, 0.46, [(gunshot, 2200, SR / 2, 0.018, 0.85)],
                                       (220, 6000), 0.05, 1.0, (170, 60), 0.035, 0.42, 3400, 0.15, 0.32, 2.8))

    # Pistols: the n4 shot as the crack, a short body; the magnums borrow the
    # big smgshoot2 boom.
    write("dev_pistol_9mm.wav", report(19, 0.34, [(gunshot, 1500, SR / 2, 0.02, 0.9)],
                                       (300, 5500), 0.025, 0.9, (230, 90), 0.025, 0.35, 3000, 0.09, 0.2, 2.4))
    write("dev_pistol_45.wav", report(1911, 0.38, [(gunshot, 1200, SR / 2, 0.022, 0.85), (smgshoot, 100, 5000, 0.05, 0.35)],
                                      (200, 4500), 0.03, 0.85, (180, 65), 0.03, 0.45, 2600, 0.11, 0.22, 2.5))
    write("dev_pistol_magnum.wav", report(44, 0.55, [(gunshot, 1000, SR / 2, 0.03, 1.0), (smgshoot, 60, 5000, 0.12, 0.7)],
                                          (150, 4000), 0.05, 0.6, (140, 45), 0.05, 0.5, 2200, 0.2, 0.3, 2.8))

    # Historical pistol / shotgun (CC BY 3.0): from the shot itself (the
    # recordings had a 160-195 ms lead-in), plus a crack and body.
    write("dev_historical_pistol.wav", report(14, 0.45, [(hist_pistol, 0, SR / 2, 0.25, 1.0), (gunshot, 1800, SR / 2, 0.015, 0.55)],
                                              (300, 5000), 0.025, 0.45, (200, 70), 0.03, 0.2, 2600, 0.1, 0.1, 2.2))
    write("dev_historical_shotgun.wav", report(12, 0.6, [(hist_shotgun, 0, SR / 2, 0.3, 1.0), (gunshot, 1200, SR / 2, 0.02, 0.6)],
                                               (200, 5000), 0.045, 0.55, (120, 45), 0.05, 0.4, 2400, 0.18, 0.2, 2.4))

    # Onset trim only (level and character unchanged).
    write("dev_historical_rifle.wav", trimmed(load("historical_rifle_src.wav"), dur=0.64))
    write("dev_sks.wav", trimmed(load("sks_src.wav"), dur=0.64))
    write("dev_musket.wav", trimmed(load("musket_src.wav")))
    # Historical LMG (CC BY 4.0): onset-trimmed with a crack added (it was
    # dull: 7 % of its energy above 2 kHz).
    write("dev_historical_lmg.wav", report(1915, 0.6, [(load("historical_lmg_src.wav"), 0, SR / 2, 0.3, 1.0),
                                                       (gunshot, 1600, SR / 2, 0.025, 0.85)],
                                           (220, 5500), 0.04, 0.3, (160, 55), 0.04, 0.25, 2800, 0.15, 0.12, 2.2))


if __name__ == "__main__":
    main()
