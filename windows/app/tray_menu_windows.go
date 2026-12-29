package main

import (
	"github.com/egoist/mygo"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"github.com/oubigfa/freetype/windows/app/mascot"
)

// mygo owns the popup, keyboard navigation and selection. Only service commands
// run in the background, so opening settings and quitting stay on the UI thread.
func (a *app) trayMenu() *mygo.Menu {
	request := func(r Request) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) { go a.client.Call(r) }
	}
	items := []*mygo.MenuItem{
		{Label: "打开设置", Click: func(*mygo.MenuItem, *mygo.Window) { a.openSettings() }},
		{Label: "切换中文 / 英文", Click: request(op("toggle_mode"))},
		{Label: "中文 / 英文标点", Click: request(command("toggle_punct"))},
		{Label: "简体 / 繁体", Click: request(command("toggle_traditional"))},
		{Label: "显示 / 隐藏悬浮状态栏", Click: request(command("toggle_status_bar"))},
	}
	if a.mascotEnabled {
		items = append(items,
			mygo.Separator(),
			&mygo.MenuItem{Label: mascotText(a.mascotLanguage, "显示 / 隐藏宠物"), Click: func(*mygo.MenuItem, *mygo.Window) { a.toggleMascotField("visible") }},
			&mygo.MenuItem{Label: mascotText(a.mascotLanguage, "锁定宠物鼠标穿透"), Click: func(*mygo.MenuItem, *mygo.Window) { a.toggleMascotField("clickThroughLocked") }},
		)
	}
	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{Label: "重新载入设置和词库", Click: request(op("reload"))},
		mygo.Separator(),
		&mygo.MenuItem{Label: "关闭设置和托盘", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	)
	return mygo.NewMenu(items)
}

func (a *app) toggleMascotField(field string) {
	if a.mascot == nil {
		return
	}
	dir := a.mascot.DataDir()
	s := mascot.LoadSettings(dir)
	switch field {
	case "visible":
		s.Visible = !s.Visible
	case "clickThroughLocked":
		s.ClickThroughLocked = !s.ClickThroughLocked
	default:
		return
	}
	if err := mascot.SaveSettings(dir, s); err != nil {
		return
	}
	a.mascot.Sync(s)
	mygo.RunOnMain(func() {
		if a.settings != nil && a.win != nil {
			st := a.settings
			ui.Update(a.win, func() { st.mascotSettings = s })
		}
	})
}
