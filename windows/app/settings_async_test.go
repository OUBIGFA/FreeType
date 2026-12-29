package main

import (
	"testing"
	"time"
)

type delayedSettingsBackend struct {
	Backend
	operation string
	wait      <-chan struct{}
}

func (b delayedSettingsBackend) Call(r Request) (Response, error) {
	if r["op"] == b.operation {
		<-b.wait
	}
	return b.Backend.Call(r)
}

func TestRefreshShowsSettingsBeforeSlowLists(t *testing.T) {
	_, backend := newTestSettings()
	backend.common = []string{"已有的常用语"}
	wait := make(chan struct{})
	s := newSettings(delayedSettingsBackend{backend, "list_dictionaries", wait}, "test")
	changes := make(chan func(), 2)
	s.apply = func(fn func()) { changes <- fn }
	s.refresh()
	select {
	case apply := <-changes:
		apply()
	case <-time.After(time.Second):
		close(wait)
		t.Fatal("常规设置仍在等待词库列表")
	}
	// Both editors replace the entire list. A keyboard submit during startup
	// must leave the draft intact until the original entries are available.
	s.newCode, s.newText, s.newCommon = "cs", "新短语", "新常用语"
	s.addPhrase()
	s.addCommonPhrase()
	close(wait)
	if s.phrasesBusy || s.commonBusy {
		t.Fatal("读取列表前就提交了整表替换")
	}
	if !s.status.Ready || !s.loaded || s.config.PageSize != 6 {
		t.Fatal("首屏没有显示服务状态和实际设置")
	}
	select {
	case apply := <-changes:
		apply()
	case <-time.After(time.Second):
		t.Fatal("后续列表没有返回")
	}
	if len(s.phrases) != 1 || len(s.common) != 1 || s.newText != "新短语" || s.newCommon != "新常用语" {
		t.Fatal("读取列表后缺少已有条目或新输入")
	}
	s.inline = true
	s.addPhrase()
	s.addCommonPhrase()
	if len(backend.phrases) != 2 || len(backend.common) != 2 {
		t.Fatal("加载后添加新条目时覆盖了已有条目")
	}
}

func TestLateListsKeepEditsAfterAnotherRefresh(t *testing.T) {
	s, _ := newTestSettings()
	s.inline = false
	changes := make(chan func(), 1)
	s.apply = func(fn func()) { changes <- fn }
	s.refresh()
	(<-changes)()
	oldLists := <-changes
	s.inline = true
	s.newCode, s.newText, s.newCommon = "cs", "新短语", "新常用语"
	s.addPhrase()
	s.addCommonPhrase()
	oldLists()
	if len(s.phrases) != 2 || len(s.common) != 1 {
		t.Fatal("晚到的列表覆盖了刚保存的条目")
	}
}

type delayedConfigBackend struct {
	requests chan Config
	release  chan struct{}
}

func (b *delayedConfigBackend) Call(r Request) (Response, error) {
	c := r["config"].(Config)
	b.requests <- c
	<-b.release
	return Response{OK: true, Config: &c}, nil
}

func TestRapidConfigEditsStayOrderedAndDoNotRevertNewerUI(t *testing.T) {
	b := &delayedConfigBackend{requests: make(chan Config, 2), release: make(chan struct{}, 2)}
	s := newSettings(b, "0.0.1")
	changes := make(chan func(), 2)
	s.apply = func(fn func()) { changes <- fn }
	s.config.FontSize = 20
	s.saveConfig()
	first := <-b.requests
	s.config.FontSize = 24
	s.saveConfig()
	select {
	case <-b.requests:
		b.release <- struct{}{}
		b.release <- struct{}{}
		t.Fatal("new config was sent before the previous save completed")
	case <-time.After(50 * time.Millisecond):
	}
	b.release <- struct{}{}
	select {
	case change := <-changes:
		change()
	case <-time.After(time.Second):
		t.Fatal("first save did not complete")
	}
	if s.config.FontSize != 24 {
		t.Fatal("old response reverted the newer edit")
	}
	second := <-b.requests
	b.release <- struct{}{}
	(<-changes)()
	if first.FontSize != 20 || second.FontSize != 24 || s.config.FontSize != 24 {
		t.Fatalf("save order or final state changed: %d %d %d", first.FontSize, second.FontSize, s.config.FontSize)
	}
}

func TestCommandReplyDoesNotOverwriteANewerSettingsEdit(t *testing.T) {
	s, _ := newTestSettings()
	s.inline = false
	changes := make(chan func(), 1)
	s.apply = func(fn func()) { changes <- fn }
	s.run(op("toggle_mode"))
	oldReply := <-changes
	// A command read the old config, but its UI callback was queued behind a new edit.
	s.inline = true
	s.config.FontSize = 24
	s.saveConfig()
	oldReply()
	if s.config.FontSize != 24 {
		t.Fatal("an earlier command response reverted the saved font size")
	}
}

func TestOlderRefreshCannotOverwriteTheLatestSnapshot(t *testing.T) {
	s, backend := newTestSettings()
	s.inline = false
	changes := make(chan func(), 1)
	s.apply = func(fn func()) { changes <- fn }
	s.refresh()
	oldReply := <-changes
	backend.config.PageSize = 9
	s.refresh()
	newReply := <-changes
	newReply()
	oldReply()
	if s.config.PageSize != 9 {
		t.Fatal("an earlier refresh replaced the current settings snapshot")
	}
}

func TestConfigReadFailureIsVisibleAndKeepsTheLastSettings(t *testing.T) {
	s, backend := newTestSettings()
	backend.failRequest = "get_config"
	s.notice = ""
	s.refresh()
	if s.notice == "" || s.config.PageSize != 6 {
		t.Fatal("a failed config read must retain settings and show an error")
	}
}

func TestPhraseEditsWaitForTheSavedListAndKeepTheNextInput(t *testing.T) {
	for _, common := range []bool{false, true} {
		t.Run(map[bool]string{false: "quick", true: "common"}[common], func(t *testing.T) {
			s, backend := newTestSettings()
			s.phrases, backend.phrases = nil, nil
			s.common, backend.common = nil, nil
			s.inline = false
			changes := make(chan func(), 2)
			s.apply = func(fn func()) { changes <- fn }
			add := func(text string) {
				if common {
					s.newCommon = text
					s.addCommonPhrase()
				} else {
					s.newCode, s.newText = "cs", text
					s.addPhrase()
				}
			}
			add("第一条")
			first := <-changes
			add("第二条")
			// The first save's UI callback has not run; a second full-list write would lose it.
			select {
			case second := <-changes:
				second()
				t.Fatal("a second list mutation ran before the saved list was displayed")
			case <-time.After(30 * time.Millisecond):
			}
			first()
			if (common && s.newCommon != "第二条") || (!common && s.newText != "第二条") {
				t.Fatal("the first completion cleared the next input")
			}
			add("第二条")
			(<-changes)()
			if (common && len(backend.common) != 2) || (!common && len(backend.phrases) != 2) {
				t.Fatal("a saved phrase was lost")
			}
		})
	}
}

func TestScheduledColorSaveCoalescesEditsAndFlushesOnDemand(t *testing.T) {
	b := &delayedConfigBackend{requests: make(chan Config, 4), release: make(chan struct{}, 4)}
	s := newSettings(b, "0.0.1")
	changes := make(chan func(), 4)
	s.apply = func(fn func()) { changes <- fn }
	s.config.CandidateStyle = "custom"
	s.config.CandidateSkin.Background = "#111111"
	s.scheduleSaveConfig()
	s.config.CandidateSkin.Background = "#222222"
	s.scheduleSaveConfig()
	s.config.CandidateSkin.Background = "#333333"
	s.scheduleSaveConfig()
	select {
	case <-b.requests:
		t.Fatal("debounced color edits fired immediately")
	case <-time.After(40 * time.Millisecond):
	}
	select {
	case fn := <-changes:
		fn()
	case <-time.After(time.Second):
		t.Fatal("debounced save timer did not trigger")
	}
	saved := <-b.requests
	b.release <- struct{}{}
	(<-changes)()
	if saved.CandidateSkin.Background != "#333333" {
		t.Fatalf("coalesced save did not carry latest color: %+v", saved.CandidateSkin)
	}

	s.config.CandidateSkin.Background = "#444444"
	s.scheduleSaveConfig()
	s.flushPendingSave()
	flushed := <-b.requests
	b.release <- struct{}{}
	(<-changes)()
	if flushed.CandidateSkin.Background != "#444444" || s.pendingSave {
		t.Fatalf("flushPendingSave did not send immediately: %+v pending=%v", flushed.CandidateSkin, s.pendingSave)
	}
}
