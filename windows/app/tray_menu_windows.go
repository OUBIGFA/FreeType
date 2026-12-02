package main

import "github.com/egoist/mygo"

// mygo owns the popup, keyboard navigation and selection. Only service commands
// run in the background, so opening settings and quitting stay on the UI thread.
func (a *app) trayMenu() *mygo.Menu {
	request := func(r Request) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) { go a.client.Call(r) }
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "打开设置", Click: func(*mygo.MenuItem, *mygo.Window) { a.openSettings() }},
		{Label: "切换中文 / 英文", Click: request(op("toggle_mode"))},
		{Label: "中文 / 英文标点", Click: request(command("toggle_punct"))},
		{Label: "简体 / 繁体", Click: request(command("toggle_traditional"))},
		{Label: "显示 / 隐藏悬浮状态栏", Click: request(command("toggle_status_bar"))},
		mygo.Separator(),
		{Label: "重新载入设置和词库", Click: request(op("reload"))},
		mygo.Separator(),
		{Label: "关闭设置和托盘", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	})
}
