package game

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

// gunReportStats measures a decoded stereo PCM16 report: the RMS of the
// first 150 ms after the onset (dBFS), the share of that energy above
// ~2 kHz (one-pole high-pass) and the onset: where the 2 ms energy first
// reaches 25 % of its maximum (a low lead-in does not count). These told the
// old suppressed-sounding SMG click (-25.6 dB) and the late historical
// pistol / shotgun (128 / 147 ms) apart from the source reports (about -4
// dB, 10-24 % above 2 kHz).
func gunReportStats(pcm []byte) (rmsDB, highShare, onsetMs float64) {
	n := len(pcm) / 4
	x := make([]float64, n)
	peak := 0.0
	for i := range x {
		l := float64(int16(binary.LittleEndian.Uint16(pcm[i*4:])))
		r := float64(int16(binary.LittleEndian.Uint16(pcm[i*4+2:])))
		x[i] = (l + r) / 65536
		peak = math.Max(peak, math.Abs(x[i]))
	}
	w := sourceAudioSampleRate / 500
	energy := make([]float64, n)
	maxE, run := 0.0, 0.0
	for i := range x {
		run += x[i] * x[i]
		if i >= w {
			run -= x[i-w] * x[i-w]
		}
		energy[i] = run
		maxE = math.Max(maxE, run)
	}
	onset := 0
	for onset < n && energy[onset] < maxE*.25 {
		onset++
	}
	onset = max(0, onset-w)
	onsetMs = float64(onset) * 1000 / sourceAudioSampleRate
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
		return -120, 0, onsetMs
	}
	return 10 * math.Log10(sum/float64(end-start)), high / sum, onsetMs
}

// Every added firearm report (pistol, SMG, rifle, sniper, shotgun, machine
// gun) is a full, unsuppressed shot: on its mix path within 6 dB of a
// source SMG on the half-volume path, and the added (dev_) reports bright
// (> 8 % above 2 kHz; the black-powder musket boom excepted) and starting
// within 5 ms. Only the integrally suppressed AS Val (139) keeps a
// suppressed report. Reports reused from the source bank are not judged.
func TestAddedFirearmReportsAreUnsuppressed(t *testing.T) {
	a := newSourceAudioEngine()
	a.ensureAssets()
	ref, _, _ := gunReportStats(a.decodedPCM("smg3.wav"))
	ref += 20 * math.Log10(.5) // source guns play on the half-volume path
	checked := map[string]bool{}
	for _, n := range allDevelopedWeaponNumbers() {
		spec, _ := developedWeaponSpec(n)
		switch spec.Category {
		case DevelopedCategoryPistol, DevelopedCategorySMG, DevelopedCategoryRifle,
			DevelopedCategorySniper, DevelopedCategoryShotgun, DevelopedCategoryLMG:
		default:
			continue
		}
		name := strings.ToLower(sourceGunSound(n))
		if n == 139 {
			if name != "silenced1.wav" {
				t.Errorf("AS Val report %q, want the suppressed source report", name)
			}
			continue
		}
		if strings.HasPrefix(name, "silenced") {
			t.Errorf("%d %s: suppressed report %q", n, weaponDisplayName(n), name)
			continue
		}
		if checked[name] || !strings.HasPrefix(name, "dev_") {
			continue
		}
		checked[name] = true
		pcm := a.decodedPCM(name)
		if len(pcm) == 0 {
			t.Errorf("%s (gun %d) did not decode", name, n)
			continue
		}
		rms, high, onset := gunReportStats(pcm)
		level := rms + 20*math.Log10(developedGunSoundGain(n))
		t.Logf("%-27s rms %.1f dB, in match %.1f dB (source SMG %.1f), >2 kHz %2.0f %%, onset %.1f ms", name, rms, level, ref, high*100, onset)
		// The black-powder musket is deliberately the loudest report.
		if level < ref-6 || (level > ref+6 && name != "dev_musket.wav") {
			t.Errorf("%s (gun %d) plays at %.1f dB, source SMG %.1f dB", name, n, level, ref)
		}
		if high < .08 && name != "dev_musket.wav" {
			t.Errorf("%s (gun %d) has %.0f %% of its energy above 2 kHz: muffled", name, n, high*100)
		}
		if onset > 5 {
			t.Errorf("%s (gun %d) starts %.1f ms late", name, n, onset)
		}
	}
	if !sourceGunSoundLoud(98) || developedGunSoundGain(98) != 1 {
		t.Error("the generated reports play on the loud path at gain 1")
	}
}
