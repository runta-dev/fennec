package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"os"
	"path/filepath"
)

const sampleRate = 48000

type candidate struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Method      string       `json:"method"`
	Duration    float64      `json:"duration_seconds"`
	Peak        float64      `json:"peak_dbfs"`
	RMS         float64      `json:"rms_dbfs"`
	SHA256      string       `json:"sha256"`
	Data        template.URL `json:"-"`
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func sine(phase float64) float64 { return math.Sin(2 * math.Pi * phase) }

func envelope(seconds, duration, attack, decay float64) float64 {
	if seconds < 0 || seconds >= duration {
		return 0
	}
	return (1 - math.Exp(-seconds/attack)) * math.Exp(-seconds/decay) * math.Min(1, math.Pow((duration-seconds)/0.045, 2))
}

func tone(output []float64, start, duration, frequency, gain, attack, decay float64, partials [][3]float64) {
	for index := range output {
		seconds := float64(index)/sampleRate - start
		if seconds < 0 || seconds >= duration {
			continue
		}
		for _, partial := range partials {
			output[index] += gain * partial[1] * sine(frequency*partial[0]*seconds) * envelope(seconds, duration, attack, decay*partial[2])
		}
	}
}

func synthesize(choice candidate) []float64 {
	output := make([]float64, int(choice.Duration*sampleRate))
	switch choice.ID {
	case "01-ear-perk":
		partials := [][3]float64{{1, 1, 1}, {2.76, .19, .35}, {5.4, .035, .2}}
		tone(output, 0, .35, 698.456, 1, .003, .075, partials)
		tone(output, .135, .385, 1046.502, .76, .004, .095, partials)
	case "02-amber-bell":
		partials := [][3]float64{{1, 1, 1}, {2, .12, .6}, {2.98, .055, .4}}
		tone(output, 0, .78, 659.255, 1, .014, .20, partials)
		tone(output, .11, .67, 987.767, .35, .018, .18, partials)
	case "03-fox-call":
		for index := range output {
			seconds := float64(index) / sampleRate
			phase := 540*seconds + 280*(seconds-.065*(1-math.Exp(-seconds/.065)))
			output[index] = envelope(seconds, .46, .012, .105) * (sine(phase) + .13*sine(2*phase+.08*sine(8*seconds)))
		}
	case "04-sand-step":
		partials := [][3]float64{{1, 1, 1}, {1.51, .24, .55}, {3.03, .08, .25}}
		tone(output, 0, .31, 440, 1, .005, .055, partials)
		tone(output, .14, .44, 587.33, .8, .006, .085, partials)
	case "05-dune-glow":
		partials := [][3]float64{{1, 1, 1}, {2, .08, .6}}
		tone(output, 0, .68, 523.251, 1, .025, .17, partials)
		tone(output, .065, .615, 659.255, .58, .035, .17, partials)
		tone(output, .13, .55, 783.991, .34, .035, .15, partials)
	case "06-tail-flick":
		for index := range output {
			seconds := float64(index) / sampleRate
			phase := 880*seconds + 95*.022*(1-math.Exp(-seconds/.022))
			output[index] = envelope(seconds, .40, .004, .062) * (sine(phase) + .16*sine(2*phase+.28*math.Exp(-seconds/.035)))
		}
	}
	return output
}

func encode(output []float64) ([]byte, float64, float64) {
	var sum, peak float64
	for _, value := range output {
		sum += value * value
		peak = math.Max(peak, math.Abs(value))
	}
	gain := math.Min(math.Pow(10, -23.0/20)/math.Sqrt(sum/float64(len(output))), .35/peak)
	var pcm bytes.Buffer
	sum, peak = 0, 0
	for _, value := range output {
		sample := int16(math.Round(value * gain * 32767))
		must(binary.Write(&pcm, binary.LittleEndian, sample))
		actual := float64(sample) / 32768
		sum += actual * actual
		peak = math.Max(peak, math.Abs(actual))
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
	return wav.Bytes(), 20 * math.Log10(peak), 20 * math.Log10(math.Sqrt(sum/float64(len(output))))
}

func main() {
	if len(os.Args) != 2 {
		panic("usage: go run generate.go OUTPUT_DIRECTORY")
	}
	directory := os.Args[1]
	must(os.MkdirAll(directory, 0755))
	choices := []candidate{
		{ID: "01-ear-perk", Name: "Ear Perk", Description: "Two clear wooden notes, with a quick upward hop.", Method: "Additive wooden-bar modes at 1, 2.76 and 5.4 times the fundamental; F5 to C6, 135 ms apart.", Duration: .52},
		{ID: "02-amber-bell", Name: "Amber Bell", Description: "A soft, warm bell with a gently fading halo.", Method: "Low-brightness additive bell; E5 with a quiet B5 response, fast-decaying upper partials.", Duration: .78},
		{ID: "03-fox-call", Name: "Fox Call", Description: "A tiny rising chirp: alert, rounded and playful.", Method: "Continuous exponential pitch rise from 540 toward 820 Hz, soft second harmonic and decaying amplitude; no animal recording.", Duration: .46},
		{ID: "04-sand-step", Name: "Sand Step", Description: "Two muted ceramic taps, dry and understated.", Method: "Short inharmonic modal synthesis at 1, 1.51 and 3.03 ratios; A4 to D5, 140 ms apart.", Duration: .58},
		{ID: "05-dune-glow", Name: "Dune Glow", Description: "A small, warm chord that opens and disappears.", Method: "Staggered C5, E5 and G5 sine-based voices, 65 ms apart, soft attacks and restrained second harmonics.", Duration: .68},
		{ID: "06-tail-flick", Name: "Tail Flick", Description: "One compact, springy pluck with almost no tail.", Method: "Damped sine pluck settling from 975 to 880 Hz with a brief phase-modulated second harmonic.", Duration: .40},
	}
	for index := range choices {
		choice := &choices[index]
		wav, peak, rms := encode(synthesize(*choice))
		choice.Peak, choice.RMS = peak, rms
		digest := sha256.Sum256(wav)
		choice.SHA256 = hex.EncodeToString(digest[:])
		choice.Data = template.URL("data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wav))
		must(os.WriteFile(filepath.Join(directory, choice.ID+".wav"), wav, 0644))
		fmt.Printf("%s %.2fs peak %.2f dBFS RMS %.2f dBFS\n", choice.ID, choice.Duration, peak, rms)
	}
	manifest, err := json.MarshalIndent(choices, "", "  ")
	must(err)
	must(os.WriteFile(filepath.Join(directory, "manifest.json"), append(manifest, '\n'), 0644))
	page, err := template.New("audition").Parse(pageHTML)
	must(err)
	file, err := os.Create(filepath.Join(directory, "index.html"))
	must(err)
	must(page.Execute(file, choices))
	must(file.Close())
}

const pageHTML = `<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Fennec · Notification sounds</title>
<style>
:root{color-scheme:light dark;--bg:#faf9f7;--fg:#292622;--muted:#6d655d;--line:#ded8d0;--accent:#99501d}*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:16px/1.5 system-ui,-apple-system,sans-serif}main{max-width:820px;margin:0 auto;padding:48px 24px}h1{font-size:28px;font-weight:500;letter-spacing:-.7px;margin:8px 0}header p{color:var(--muted);margin:8px 0 24px}.brand{font-size:13px;color:var(--accent);letter-spacing:2px}.row{display:grid;grid-template-columns:32px 1fr auto;gap:14px;align-items:center;padding:22px 0;border-top:1px solid var(--line)}.number{color:var(--muted);font-size:13px}.name{font-weight:500}.description{font-size:14px;color:var(--muted);margin:4px 0}.actions{display:flex;align-items:center;gap:14px}button{font:inherit;color:var(--fg);border:1px solid var(--line);background:transparent;border-radius:8px;padding:9px 16px;min-width:76px;cursor:pointer}button:hover{background:var(--line)}button:focus-visible,a:focus-visible{outline:2px solid var(--accent);outline-offset:4px}a{color:var(--muted);font-size:13px}.toolbar{display:flex;align-items:center;gap:12px;margin:24px 0;font-size:14px;color:var(--muted)}input{accent-color:var(--accent);width:130px}footer{border-top:1px solid var(--line);padding-top:18px;color:var(--muted);font-size:13px}#status{min-height:24px;font-size:13px;color:var(--accent)}@media(prefers-color-scheme:dark){:root{--bg:#191817;--fg:#eee8e1;--muted:#aaa198;--line:#3b3632;--accent:#efad79}}@media(max-width:540px){main{padding:28px 18px}.row{grid-template-columns:24px 1fr;gap:10px}.actions{grid-column:2}.toolbar{flex-wrap:wrap}h1{font-size:25px}}
</style>
<main><header><div class="brand">FENNEC</div><h1>Notification sounds</h1><p>Six original sketches. Light, attentive, warm.</p></header>
<div class="toolbar"><label for="volume">Preview volume</label><input id="volume" type="range" min="0" max="1" step="0.05" value="0.65"><output id="level" for="volume">65%</output></div>
<div id="status" role="status" aria-live="polite">Choose a sound to listen.</div>
{{range .}}<section class="row"><div class="number">{{slice .ID 0 2}}</div><div><div class="name">{{.Name}}</div><p class="description">{{.Description}}</p><span class="description">{{printf "%.2f" .Duration}} s</span></div><div class="actions"><button type="button" data-audio="{{.ID}}" data-name="{{.Name}}" aria-label="Play {{.Name}}">Play</button><a href="{{.Data}}" download="{{.ID}}.wav" aria-label="Download {{.Name}} WAV">WAV</a></div><audio id="{{.ID}}" preload="auto" src="{{.Data}}"></audio></section>{{end}}
<footer>Original code synthesis · No sampled recordings · Works offline<br>These are candidates; the app's current sound is unchanged. Reply with a name or number to choose.</footer>
</main><script>
const sounds=[...document.querySelectorAll('audio')];
const buttons=[...document.querySelectorAll('button[data-audio]')];
const volume=document.getElementById('volume');
const status=document.getElementById('status');
let revision=0;
function stopAll(){for(const sound of sounds){sound.pause();sound.currentTime=0;}for(const button of buttons)button.textContent='Play';}
volume.addEventListener('input',()=>{document.getElementById('level').textContent=Math.round(volume.value*100)+'%';for(const sound of sounds)sound.volume=Number(volume.value);});
for(const button of buttons){button.addEventListener('click',async()=>{const sound=document.getElementById(button.dataset.audio);const wasPlaying=!sound.paused;const attempt=++revision;stopAll();if(wasPlaying){status.textContent='Stopped.';return;}sound.volume=Number(volume.value);button.textContent='Stop';status.textContent=button.dataset.name;try{await sound.play();}catch(error){if(attempt!==revision)return;button.textContent='Play';status.textContent='Playback unavailable. Use the WAV link to open this sound.';}});document.getElementById(button.dataset.audio).addEventListener('ended',()=>{button.textContent='Play';});}
document.addEventListener('visibilitychange',()=>{if(document.hidden){revision++;stopAll();}});
</script></html>`
