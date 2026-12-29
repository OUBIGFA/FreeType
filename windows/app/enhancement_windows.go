package main

import (
	"fmt"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"golang.org/x/sys/windows"
	"syscall"
	"unsafe"
)

func (s *settings) enhancementRow(c *ui.Context) {
	s.refreshEnhancement()
	for i, m := range enhancementSources {
		v := &s.models[i]
		item := setting("features/" + m.name + " 增强模型")
		desc := item.Description
		errMsg := v.status.Error
		if s.downloadingModel == m.id {
			desc = v.progress.label()
			errMsg = ""
		}
		meta := func() {
			switch {
			case s.downloadingModel == m.id:
				statusPill(c, "下载中", pillNeutral)
			case v.status.Enabled && v.status.State == "ready":
				statusPill(c, "已启用", pillActive)
			case v.status.Enabled && v.status.State == "loading":
				statusPill(c, "正在加载", pillNeutral)
			case v.status.Enabled && v.status.State == "error":
				statusPill(c, "加载失败", pillDanger)
			case v.installed != "":
				statusPill(c, "未启用", pillNeutral)
			default:
				statusPill(c, "未下载", pillNeutral)
			}
			if v.installed != "" && s.downloadingModel != m.id {
				statusPill(c, v.installed, pillNeutral)
			}
			if v.latest != "" && v.latest != v.installed {
				statusPill(c, "上游 "+v.latest, pillNeutral)
			}
		}
		s.settingBlock(c, item.ID, func() {
			rowWithMeta(c, item.Title, meta, desc, errMsg, func() {
				if s.downloadingModel == m.id {
					if v.progress.total > 0 {
						ui.Progress(c, float64(v.progress.received)/float64(v.progress.total)).Width(textSize(c, 80)).Label(m.name + " 下载进度")
					}
					if s.enhancementCancel != nil && v.progress.stage != "正在应用模型" && actionButton(c, "取消下载").Clicked() {
						s.enhancementCancel()
						s.enhancementCancel = nil
						v.progress = modelProgress{stage: "正在取消下载"}
					}
					return
				}
				if v.installed != "" {
					toggle, action := "启用", "enable"
					if v.status.Enabled {
						toggle, action = "关闭", "disable"
					}
					if actionButton(c, toggle).Disabled(s.enhancementBusy).Clicked() {
						s.modelAction(i, action)
					}
				}
				if actionButton(c, "检查更新").Disabled(s.enhancementBusy).Clicked() {
					s.modelAction(i, "check")
				}
				title := "下载"
				if v.installed != "" {
					title = "更新模型"
				}
				if actionButton(c, title).Disabled(s.enhancementBusy).Clicked() {
					s.modelAction(i, "download")
				}
				if v.installed != "" && actionButton(c, "删除").Disabled(s.enhancementBusy).Clicked() {
					v.confirmDelete = true
				}
				if actionButton(c, "说明").Clicked() {
					s.openLink("https://github.com/" + m.repo)
				}
			})
		})
		if confirmDialog(c, &v.confirmDelete, "删除 "+m.name+" 模型", "关闭此模型并将下载文件移到回收站", "取消", "删除") == 1 {
			s.modelAction(i, "remove")
		}
	}
}

func trashFile(path string) error {
	// A double-NUL list is required by SHFileOperation. Shell errors leave the
	// file in place; there is deliberately no permanent-delete fallback.
	chars, err := syscall.UTF16FromString(path)
	if err != nil {
		return err
	}
	chars = append(chars, 0)
	type operation struct {
		Window   uintptr
		Function uint32
		From, To *uint16
		Flags    uint16
		Aborted  int32
		Mappings uintptr
		Title    *uint16
	}
	op := operation{Function: 3, From: &chars[0], Flags: 0x40 | 0x10 | 0x400 | 0x4}
	code, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW").Call(uintptr(unsafe.Pointer(&op)))
	if code != 0 || op.Aborted != 0 {
		return fmt.Errorf("无法将模型移到回收站，文件已保留（%d）", code)
	}
	return nil
}
