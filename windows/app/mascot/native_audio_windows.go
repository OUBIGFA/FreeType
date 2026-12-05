package mascot

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"unicode/utf16"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/mp3"
)

//go:embed assets/purring-cat.mp3
var purringAudio []byte

type soundRequest struct {
	state      string
	pet, sleep bool
}
type nativeAudio struct {
	requests chan soundRequest
	stop     chan struct{}
	done     chan struct{}
	once     sync.Once
}

func newNativeAudio() *nativeAudio {
	a := &nativeAudio{requests: make(chan soundRequest, 1), stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(a.done)
		var sound *audio.Sound
		var player *audio.Player
		defer func() {
			if player != nil {
				player.Close()
			}
		}()
		for {
			select {
			case <-a.stop:
				return
			case request := <-a.requests:
				volume := 0.
				if request.state == "petting" && request.pet {
					volume = .85 * .55
				} else if request.state == "sleeping" && request.sleep {
					volume = .4 * .55
				}
				if volume == 0 {
					if player != nil {
						player.Close()
						player = nil
					}
					if !request.pet && !request.sleep {
						sound = nil
					}
					continue
				}
				if sound == nil {
					var err error
					sound, err = audio.DecodeSound(purringAudio)
					if err != nil {
						fmt.Fprintln(os.Stderr, "无法读取宠物声音：", err)
						continue
					}
				}
				if player == nil {
					player = sound.NewPlayer()
					player.SetLoop(true)
					player.SetVolume(volume)
					player.Play()
				} else {
					player.SetVolume(volume)
				}
			}
		}
	}()
	return a
}
func (a *nativeAudio) update(state string, settings Settings) {
	r := soundRequest{state, settings.PurrPet, settings.PurrSleep}
	select {
	case a.requests <- r:
	default:
		select {
		case <-a.requests:
		default:
		}
		select {
		case a.requests <- r:
		default:
		}
	}
}
func (a *nativeAudio) close() { a.once.Do(func() { close(a.stop); <-a.done }) }

// Windows' installed speech voices replace Web Speech. The fixed helper reads
// JSON from stdin, so user text is never interpreted as a command. It lives only
// for the duration of a reminder and is cancelled when the mascot exits.
const reminderSpeechScript = `$ErrorActionPreference='Stop'
[Console]::InputEncoding=[Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
$inputData=[Console]::In.ReadToEnd() | ConvertFrom-Json
Add-Type -AssemblyName System.Speech
$speaker=New-Object System.Speech.Synthesis.SpeechSynthesizer
try {
 $language=$inputData.language
 if ($language -eq 'auto') { $language=[Globalization.CultureInfo]::CurrentUICulture.Name }
 # English is stored as 'en'; installed voices carry regional names such as en-US.
 $voices=@($speaker.GetInstalledVoices() | Where-Object {$_.Enabled -and ($_.VoiceInfo.Culture.Name -eq $language -or ($language -eq 'en' -and $_.VoiceInfo.Culture.TwoLetterISOLanguageName -eq 'en'))})
 if ($voices.Count -eq 0) { exit 0 }
 $speaker.SelectVoice($voices[0].VoiceInfo.Name)
 $speaker.Speak([string]$inputData.text)
} finally { $speaker.Dispose() }
`

func speakReminder(ctx context.Context, text, language string) error {
	wide := utf16.Encode([]rune(reminderSpeechScript))
	encoded := make([]byte, len(wide)*2)
	for i, c := range wide {
		binary.LittleEndian.PutUint16(encoded[i*2:], c)
	}
	payload, err := json.Marshal(map[string]string{"text": text, "language": language})
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Stdin = bytes.NewReader(payload)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("本地语音提醒失败：%w；%s", err, output)
	}
	return nil
}
