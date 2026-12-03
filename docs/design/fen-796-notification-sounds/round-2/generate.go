package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

const sampleRate = 48000

type pulse struct {
	Start      float64 `json:"start_seconds"`
	Duration   float64 `json:"duration_seconds"`
	From       float64 `json:"start_hz"`
	To         float64 `json:"end_hz"`
	Brightness float64 `json:"second_harmonic"`
	Gain       float64 `json:"relative_gain"`
}

type candidate struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Duration    float64 `json:"duration_seconds"`
	Pulses      []pulse `json:"pulses"`
	Peak        float64 `json:"peak_dbfs"`
	RMS         float64 `json:"rms_dbfs"`
	SHA256      string  `json:"sha256"`
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func synthesize(choice candidate) []float64 {
	samples := make([]float64, int(math.Round(choice.Duration*sampleRate)))
	for _, voice := range choice.Pulses {
		for index := range samples {
			seconds := float64(index)/sampleRate - voice.Start
			if seconds < 0 || seconds >= voice.Duration {
				continue
			}
			position := seconds / voice.Duration
			attack := math.Min(1, seconds/.007)
			attack = .5 - .5*math.Cos(math.Pi*attack)
			release := math.Pow(math.Cos(math.Pi*position/2), 2)
			envelope := attack * release * math.Exp(-2.4*position)
			glide := .024
			phase := 2 * math.Pi * (voice.To*seconds + (voice.From-voice.To)*glide*(1-math.Exp(-seconds/glide)))
			samples[index] += voice.Gain * envelope * (math.Sin(phase) + voice.Brightness*math.Sin(2*phase))
		}
	}
	return samples
}

func encode(samples []float64) ([]byte, float64, float64) {
	var energy, peak float64
	for _, value := range samples {
		energy += value * value
		peak = math.Max(peak, math.Abs(value))
	}
	if peak == 0 {
		panic("silent candidate")
	}
	gain := math.Min(math.Pow(10, -23.0/20)/math.Sqrt(energy/float64(len(samples))), .32/peak)
	var pcm bytes.Buffer
	energy, peak = 0, 0
	for _, value := range samples {
		sample := int16(math.Round(value * gain * 32767))
		must(binary.Write(&pcm, binary.LittleEndian, sample))
		actual := float64(sample) / 32768
		energy += actual * actual
		peak = math.Max(peak, math.Abs(actual))
	}
	if binary.LittleEndian.Uint16(pcm.Bytes()[:2]) != 0 || binary.LittleEndian.Uint16(pcm.Bytes()[pcm.Len()-2:]) != 0 {
		panic("nonzero clip boundary")
	}
	var wav bytes.Buffer
	wav.WriteString("RIFF")
	must(binary.Write(&wav, binary.LittleEndian, uint32(36+pcm.Len())))
	wav.WriteString("WAVEfmt ")
	for _, value := range []any{uint32(16), uint16(1), uint16(1), uint32(sampleRate), uint32(sampleRate * 2), uint16(2), uint16(16)} {
		must(binary.Write(&wav, binary.LittleEndian, value))
	}
	wav.WriteString("data")
	must(binary.Write(&wav, binary.LittleEndian, uint32(pcm.Len())))
	wav.Write(pcm.Bytes())
	return wav.Bytes(), 20 * math.Log10(peak), 20 * math.Log10(math.Sqrt(energy/float64(len(samples))))
}

func main() {
	if len(os.Args) != 2 {
		panic("usage: go run generate.go OUTPUT_DIRECTORY")
	}
	directory := os.Args[1]
	must(os.MkdirAll(directory, 0755))
	choices := []candidate{
		{ID: "r2-01-soft-pop", Name: "Soft Pop", Description: "One low, rounded pop; minimal and warm.", Duration: .22, Pulses: []pulse{{0, .22, 640, 510, .025, 1}}},
		{ID: "r2-02-clear-pop", Name: "Clear Pop", Description: "One brighter pop with a small downward pitch bend.", Duration: .24, Pulses: []pulse{{0, .24, 1060, 840, .11, 1}}},
		{ID: "r2-03-soft-double", Name: "Soft Double", Description: "Two warm, close-pitched bubbles; a quiet upward response.", Duration: .26, Pulses: []pulse{{0, .115, 650, 570, .035, 1}, {.145, .115, 740, 650, .035, .85}}},
		{ID: "r2-04-even-double", Name: "Even Double", Description: "Two clean same-pitch dots, with a softer second dot.", Duration: .29, Pulses: []pulse{{0, .10, 770, 700, .06, 1}, {.15, .14, 770, 700, .06, .78}}},
		{ID: "r2-05-up-double", Name: "Up Double", Description: "A compact low-high pair with a brighter second pop.", Duration: .31, Pulses: []pulse{{0, .12, 650, 600, .04, 1}, {.15, .16, 900, 810, .09, .85}}},
		{ID: "r2-06-tiny-triple", Name: "Tiny Triple", Description: "Three tiny rounded dots that rise, then settle.", Duration: .36, Pulses: []pulse{{0, .085, 720, 660, .04, .85}, {.115, .085, 890, 800, .06, .75}, {.23, .13, 800, 720, .04, 1}}},
	}
	for index := range choices {
		choice := &choices[index]
		wav, peak, rms := encode(synthesize(*choice))
		choice.Peak, choice.RMS = peak, rms
		digest := sha256.Sum256(wav)
		choice.SHA256 = hex.EncodeToString(digest[:])
		must(os.WriteFile(filepath.Join(directory, choice.ID+".wav"), wav, 0644))
		fmt.Printf("%s %.2fs peak %.2f dBFS RMS %.2f dBFS\n", choice.ID, choice.Duration, peak, rms)
	}
	manifest, err := json.MarshalIndent(choices, "", "  ")
	must(err)
	must(os.WriteFile(filepath.Join(directory, "manifest.json"), append(manifest, '\n'), 0644))
}
