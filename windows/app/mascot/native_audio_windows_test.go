package mascot

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestReminderEnglishSelectsInstalledRegionalVoice(t *testing.T) {
	run := func(script string, input []byte) string {
		t.Helper()
		// Each helper has its own hang guard; earlier PowerShell startups must not
		// consume the time available to select a voice in a later independent call.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
		command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		command.Stdin = bytes.NewReader(input)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("local voice selection failed: %v; context: %v; %s", err, ctx.Err(), output)
		}
		return strings.TrimSpace(string(output))
	}
	// Enumerate actual installed voices; testing selection must not play sound on
	// the user's speakers. Only the final speech output is replaced below.
	installed := run(`Add-Type -AssemblyName System.Speech
$speaker=New-Object System.Speech.Synthesis.SpeechSynthesizer
try { $speaker.GetInstalledVoices() | Where-Object {$_.Enabled -and $_.VoiceInfo.Culture.TwoLetterISOLanguageName -eq 'en'} | ForEach-Object {$_.VoiceInfo.Culture.Name} } finally { $speaker.Dispose() }`, nil)
	if installed == "" {
		t.Skip("no English voice is installed")
	}
	script := strings.Replace(reminderSpeechScript, "$speaker.Speak([string]$inputData.text)", "$speaker.Voice.Culture.Name", 1)
	for _, language := range []string{"en", strings.Fields(installed)[0]} {
		payload, _ := json.Marshal(map[string]string{"text": "Reminder", "language": language})
		selected := run(script, payload)
		if !strings.HasPrefix(selected, "en-") {
			t.Errorf("language %q selected %q; installed English voices: %s", language, selected, installed)
		}
	}
	if selected := run(script, []byte(`{"text":"Reminder","language":"zz-ZZ"}`)); selected != "" {
		t.Errorf("unsupported language selected a different voice: %q", selected)
	}
}
