package game

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

// gunReportStats measures a decoded stereo PCM16 report: the RMS of the
// first 150 ms after the onset (dBFS) and the share of that energy above
// ~2 kHz (one-pole high-pass), the two numbers that told the old
// suppressed-sounding dev_auto_rifle.wav click (-25.6 dB) apart from the
// source SMG reports (about -4 dB, 10-24 % above 2 kHz).
func gunReportStats(pcm []byte) (rmsDB, highShare float64) {
	n := len(pcm) / 4
	x := make([]float64, n)
	peak := 0.0
	for i := range x {
		l := float64(int16(binary.LittleEndian.Uint16(pcm[i*4:])))
		r := float64(int16(binary.LittleEndian.Uint16(pcm[i*4+2:])))
		x[i] = (l + r) / 65536
		peak = math.Max(peak, math.Abs(x[i]))
	}
	start := 0
	for start < n && math.Abs(x[start]) < peak*.12 {
		start++
	}
	end := min(n, start+sourceAudioSampleRate*15/100)
	alpha := 1 / (1 + 2*math.Pi*2000/sourceAudioSampleRate)
	var sum, high, hp, prev float64
	for i := start; i < end; i++ {
		hp = alpha * (hp + x[i] - prev)
		prev = x[i]
		sum += x[i] * x[i]
		high += hp * hp
	}
	if end <= start || sum == 0 {
		return -120, 0
	}
	return 10 * math.Log10(sum/float64(end-start)), high / sum
}

// Every added SMG and rifle report is a full, unsuppressed shot: loud (on
// the loud path with its gain, within ~6 dB of a source SMG on its half
// volume path) and bright. Only the integrally suppressed AS Val (139)
// keeps a suppressed report.
func TestAddedSMGAndRifleReportsAreUnsuppressed(t *testing.T) {
	a := newSourceAudioEngine()
	a.ensureAssets()
	ref, _ := gunReportStats(a.decodedPCM("smg3.wav"))
	ref += 20 * math.Log10(.5) // source guns play on the half-volume path
	checked := map[string]bool{}
	for _, n := range allDevelopedWeaponNumbers() {
		spec, _ := developedWeaponSpec(n)
		if spec.Category != DevelopedCategorySMG && spec.Category != DevelopedCategoryRifle {
			continue
		}
		name := strings.ToLower(sourceGunSound(n))
		if n == 139 {
			if name != "silenced1.wav" {
				t.Errorf("AS Val report %q, want the suppressed source report", name)
			}
			continue
		}
		if strings.HasPrefix(name, "silenced") || name == "dev_auto_rifle.wav" {
			t.Errorf("%d %s: suppressed-sounding report %q", n, weaponDisplayName(n), name)
			continue
		}
		if checked[name] {
			continue
		}
		checked[name] = true
		rms, high := gunReportStats(a.decodedPCM(name))
		gain := 1.0
		if sourceGunSoundLoud(n) {
			gain = developedGunSoundGain(n)
		} else {
			gain = .5
		}
		level := rms + 20*math.Log10(gain)
		t.Logf("%-20s rms %.1f dB, in match %.1f dB (source SMG %.1f), >2 kHz %.0f %%", name, rms, level, ref, high*100)
		if level < ref-6 {
			t.Errorf("%s (gun %d) plays at %.1f dB, %.1f dB under a source SMG", name, n, level, ref-level)
		}
		if high < .08 {
			t.Errorf("%s (gun %d) has %.0f %% of its energy above 2 kHz: muffled", name, n, high*100)
		}
	}
}
