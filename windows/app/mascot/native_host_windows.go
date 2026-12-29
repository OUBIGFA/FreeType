package mascot

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

func (h *mascotHost) deliverInput(input CatInput) {
	mygo.RunOnMain(func() {
		if h.native != nil && !h.native.IsDestroyed() {
			wasBusy := h.native.Scene.busy
			h.native.Input(input, time.Now())
			if !h.native.paused && (!wasBusy || h.native.bitmap == nil) {
				ui.Invalidate(h.win)
			}
		}
	})
}

func (h *mascotHost) scheduleReminderClose() {
	if h.reminderTimer != nil {
		h.reminderTimer.Stop()
	}
	h.reminderTimer = time.AfterFunc(10*time.Second, func() { mygo.RunOnMain(h.closeReminder) })
}

func (h *mascotHost) watchReminders(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var previous struct {
		enabled        bool
		text, language string
		minutes        int
	}
	var due time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s := h.GetSettings()
			key := struct {
				enabled        bool
				text, language string
				minutes        int
			}{s.ReminderEnabled, s.ReminderText, s.Language, s.ReminderIntervalMinutes}
			if key != previous {
				previous = key
				due = now.Add(time.Duration(s.ReminderIntervalMinutes) * time.Minute)
			}
			if !s.ReminderEnabled || due.IsZero() || now.Before(due) {
				continue
			}
			due = now.Add(time.Duration(s.ReminderIntervalMinutes) * time.Minute)
			if s.ReminderText == "" {
				continue
			}
			if s.ReminderTextEnabled {
				h.ShowReminderBubble(s.ReminderText)
			}
			if err := speakReminder(ctx, s.ReminderText, s.Language); err != nil && ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
	}
}
