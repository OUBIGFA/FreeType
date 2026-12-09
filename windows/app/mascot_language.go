package main

import (
	"strings"

	"golang.org/x/sys/windows"
)

var mascotTranslations = map[string][2]string{
	"哈基米":      {"Hakimi", "哈基米"},
	"选择已接入的形象": {"Choose an available character", "選擇已接入的形象"},
	"从常驻切到候选窗时直接到位；候选窗移动时平缓跟随；候选窗始终在上方":           {"Place immediately when leaving the resident position; follow candidate movement smoothly; candidates stay above", "從常駐切到候選視窗時直接到位；候選視窗移動時平緩跟隨；候選視窗始終在上方"},
	"常驻桌面时右键宠物；默认打开设置；直接隐藏会关闭宠物；弹出菜单提供「设置」和「隐藏」":  {"Right-click while resident: open settings by default, hide directly to turn off the pet, or open a menu with Settings and Hide", "常駐桌面時右鍵寵物；預設開啟設定；直接隱藏會關閉寵物；彈出選單提供「設定」與「隱藏」"},
	"默认贴在候选窗右端上方并略微突出；也可选择四角":                     {"Default: above the right end with a small overhang; four corners are also available", "預設貼在候選視窗右端上方並略微突出；也可選擇四角"},
	"候选窗消失后等待再返回或隐藏；默认 1.5 秒；范围 0–60 秒":           {"Wait before returning or hiding; default 1.5 seconds; range 0–60 seconds", "候選視窗消失後等待再返回或隱藏；預設 1.5 秒；範圍 0–60 秒"},
	"与候选窗的间距；拖动后另存位置偏移":                           {"Gap from candidates; dragging saves a separate offset", "與候選視窗的間距；拖動後另存位置偏移"},
	"拖动后自动记住；重置可恢复尾部默认位置；常驻位置单独保存":                {"Dragging saves the offset; reset restores the default tail position; resident position is saved separately", "拖動後自動記住；重設可恢復尾部預設位置；常駐位置單獨儲存"},
	"开启后在桌面显示 3D 小猫，关闭后立即退出进程并释放全部资源":             {"Off by default; disabling exits the desktop pet", "預設關閉；關閉後退出桌面寵物並釋放資源"},
	"登录后随 FreeType 显示小猫；须先启用宠物":                   {"Show at login with FreeType; enable the pet first", "登入後隨 FreeType 顯示；須先啟用寵物"},
	"临时隐藏或显示小猫窗口":                                 {"Temporarily hide or show the pet", "暫時隱藏或顯示寵物"},
	"把小猫重新放回屏幕右下角":                                {"Return to the lower-right desktop corner", "把寵物放回螢幕右下角"},
	"内置 13 种毛色，也可新建不限数量的「我的猫」":                    {"13 built-in coats; create and name your own cats", "內建 13 種毛色；可新增並命名自己的貓"},
	"设置名称、花纹、五色槽含异瞳、照片本地取色和斑纹":                    {"Name, pattern, five colors, odd eyes, photo colors and marks", "名稱、花紋、五色槽、異瞳、照片本機取色與斑紋"},
	"粘贴分享的毛色码 JSON 并切换":                           {"Paste a shared coat code to import and select it", "貼上分享的毛色碼 JSON 後匯入並切換"},
	"调整桌宠缩放比例，范围 10%–150%，默认 60%":                 {"10%–150%; default 60%; release to apply on desktop", "10%–150%；預設 60%；放開滑桿後套用到桌面"},
	"调整桌面显示不透明度，范围 10%–100%，默认 100%":              {"10%–100%; default 100%", "10%–100%；預設 100%"},
	"在 65% 紧凑、98 键紧凑与 104 全键盘之间切换":                {"65% compact, 98 compact or 104 full keyboard", "65% 緊湊、98 鍵緊湊或 104 全鍵盤"},
	"范围 0–6 像素；设为 0 关闭白边":                         {"0–6 pixels; 0 removes the outline", "0–6 像素；設為 0 關閉白邊"},
	"打字时弹出字母；隐私模式开启时隐藏字母":                         {"Floating letters while typing; hidden in privacy mode", "打字時彈出字母；隱私模式開啟時隱藏"},
	"只保留左右手动作提示，不显示具体按键":                          {"Only left and right paw taps; no specific keys", "只保留左右手動作；不顯示具體按鍵"},
	"把小鼠标和对应猫爪放到键盘左侧":                             {"Place the mouse and paw on the left", "把滑鼠與對應貓爪放到左側"},
	"无操作后随机舔爪、舔毛、揣手、蜷缩、伸懒腰、打哈欠和甩尾巴":               {"Groom, loaf, curl, stretch, yawn and flick the tail while idle", "閒置時舔爪、舔毛、揣手、蜷縮、伸懶腰、打哈欠與甩尾"},
	"无操作达到指定时间后进入睡眠，默认 5 分钟":                      {"Sleep after inactivity; default 5 minutes", "無操作達到指定時間後睡眠；預設 5 分鐘"},
	"按住猫头摸猫时播放内置呼噜录音":                             {"Hold the head to pet and purr", "按住貓頭撫摸時播放呼嚕錄音"},
	"小猫自动睡着后轻声播放呼噜录音":                             {"Purr softly during sleep", "睡著後輕聲播放呼嚕錄音"},
	"保持小猫在普通窗口与无边框全屏游戏之上，不抢焦点":                    {"Stay above ordinary windows and borderless games without taking focus", "保持在一般視窗與無邊框遊戲上方；不搶焦點"},
	"整窗不接收鼠标点击；按住 Alt 可临时拖动或右键操作":                 {"Ignore mouse clicks; hold Alt to drag or right-click", "整窗不接收點擊；按住 Alt 可暫時拖動或右鍵操作"},
	"开启后小猫窗口铺满抠像背景并以 100% 不透明度渲染，供 OBS 或直播姬色度键采集": {"Opaque chroma background for OBS window capture", "不透明去背背景；供 OBS 視窗擷取使用"},
	"选择绿幕、蓝幕或品红幕背景色":                              {"Green, blue or magenta", "選擇綠幕、藍幕或洋紅幕"},
	"仅用于以管理员身份运行的游戏；下次启用宠物时请求 UAC 授权":             {"For elevated games; asks for UAC on next pet start", "用於系統管理員遊戲；下次啟動時要求 UAC 授權"},
	"仅用于以管理员身份运行的游戏；不会影响输入法服务权限":                  {"For elevated games; input service permissions stay unchanged", "用於系統管理員遊戲；不改變輸入法服務權限"},
	"按分钟间隔使用系统本地语音朗读提醒内容，不联网；内容留空时跳过朗读":           {"Uses installed local voices; blank text skips reminders", "使用系統本機語音；內容留空時略過提醒"},
	"到点时在小猫上方弹出不抢焦点、点击穿透的文字气泡，约 10 秒后自动消失":        {"A pass-through bubble appears for 10 seconds without taking focus", "顯示不搶焦點且可點擊穿透的文字氣泡；約 10 秒後消失"},
	"范围 1–1440 分钟，默认 30 分钟；提醒后自动重新计时":             {"1–1440 minutes; default 30; repeats after each reminder", "1–1440 分鐘；預設 30；提醒後重新計時"},
	"到点朗读并显示的文字；留空时跳过朗读":                          {"Up to 120 characters; blank skips reminders", "最多 120 字；留空時略過提醒"},
	"用于宠物设置、托盘快捷项和提醒朗读":                           {"Pet settings, tray shortcuts and reminder speech", "用於寵物設定、系統匣快捷項與提醒朗讀"},
	"内置无依赖 stdio MCP 服务；关闭后工具调用会返回明确提示":           {"Allow local AI clients to read and edit cats", "允許本機 AI 用戶端讀取與編輯貓"},
	"选择常用 AI 工具并一键复制 stdio MCP 配置":                {"Choose an AI client and copy its MCP configuration", "選擇 AI 工具並複製 MCP 設定"},
	"形象":       {"Appearance", "形象"},
	"选择形象":     {"Choose a character", "選擇形象"},
	"消失后等待（秒）": {"Wait after hiding (seconds)", "消失後等待（秒）"},
	"显示模式":     {"Display mode", "顯示模式"}, "常驻桌面": {"Resident", "常駐桌面"},
	"随候选窗出现": {"With candidate window", "隨候選視窗出現"}, "随候选窗出现＋常驻": {"Candidate and resident", "隨候選視窗出現＋常駐"},
	"常驻右键操作": {"Resident right-click", "常駐右鍵操作"},
	"打开设置":   {"Open settings", "開啟設定"}, "直接隐藏": {"Hide directly", "直接隱藏"}, "弹出菜单": {"Show menu", "彈出選單"},
	"候选窗方位": {"Candidate corner", "候選視窗方位"}, "初始距离": {"Initial gap", "初始距離"},
	"候选窗尾部": {"Candidate tail", "候選視窗尾部"},
	"跟随位置":  {"Follow position", "跟隨位置"}, "重置跟随位置": {"Reset follow position", "重設跟隨位置"},
	"左上角": {"Top left", "左上角"}, "右上角": {"Top right", "右上角"}, "左下角": {"Bottom left", "左下角"}, "右下角": {"Bottom right", "右下角"},
	"跟随 FreeType 启动": {"Launch with FreeType", "隨 FreeType 啟動"},
	"打开常规设置":         {"General settings", "開啟一般設定"}, "打开软件更新": {"Software updates", "開啟軟體更新"},
	"打开项目主页":        {"Project home", "開啟專案首頁"},
	"宠物":            {"Pet", "寵物"},
	"实时预览":          {"Live preview", "即時預覽"},
	"运行提示":          {"Runtime notice", "執行提示"},
	"试打字":           {"Try typing", "試打字"},
	"试滚轮":           {"Try scrolling", "試滾輪"},
	"试睡眠":           {"Try sleep", "試睡眠"},
	"唤醒":            {"Wake up", "喚醒"},
	"启用宠物":          {"Enable pet", "啟用寵物"},
	"显示宠物":          {"Show pet", "顯示寵物"},
	"窗口位置":          {"Position", "視窗位置"},
	"回到右下角":         {"Reset position", "回到右下角"},
	"外观与毛色":         {"Appearance", "外觀與毛色"},
	"毛色与我的猫":        {"Coats and my cats", "毛色與我的貓"},
	"新建我的猫":         {"New cat", "新增我的貓"},
	"自定义猫编辑":        {"Edit custom cat", "自訂貓編輯"},
	"导入毛色码":         {"Import coat code", "匯入毛色碼"},
	"导入":            {"Import", "匯入"},
	"大小":            {"Size", "大小"},
	"透明度":           {"Opacity", "透明度"},
	"白边粗细":          {"Outline width", "白邊粗細"},
	"键盘布局":          {"Keyboard layout", "鍵盤配置"},
	"互动与行为":         {"Interaction", "互動與行為"},
	"显示按键字母":        {"Show key letters", "顯示按鍵字母"},
	"隐私模式":          {"Privacy mode", "隱私模式"},
	"鼠标在左手边":        {"Mouse on left side", "滑鼠在左手邊"},
	"闲置自由动作":        {"Idle actions", "閒置自由動作"},
	"睡眠时间":          {"Sleep after", "睡眠時間"},
	"按住呼噜声":         {"Purr when petted", "撫摸時呼嚕"},
	"自动睡眠呼噜声":       {"Purr in sleep", "睡眠時呼嚕"},
	"窗口与直播":         {"Window and capture", "視窗與直播"},
	"始终置顶":          {"Always on top", "永遠置頂"},
	"锁定鼠标穿透":        {"Lock mouse pass-through", "鎖定滑鼠穿透"},
	"直播绿幕":          {"Chroma key", "直播綠幕"},
	"抠像背景":          {"Key color", "去背背景"},
	"默认以管理员身份运行":    {"Run as administrator by default", "預設以系統管理員身分執行"},
	"以管理员身份重启宠物":    {"Restart pet as administrator", "以系統管理員身分重新啟動寵物"},
	"以管理员身份重启":      {"Restart as administrator", "以系統管理員身分重新啟動"},
	"定时语音提醒":        {"Voice reminders", "定時語音提醒"},
	"文字提醒":          {"Text bubble", "文字提醒"},
	"提醒间隔（分钟）":      {"Interval (minutes)", "提醒間隔（分鐘）"},
	"提醒间隔":          {"Interval", "提醒間隔"},
	"提醒内容":          {"Reminder text", "提醒內容"},
	"语言":            {"Language", "語言"},
	"提醒语音语言":        {"Language", "語言"},
	"AI 助手接入（MCP）":  {"AI access (MCP)", "AI 助手接入（MCP）"},
	"允许 AI 接入（MCP）": {"Allow AI access (MCP)", "允許 AI 接入（MCP）"},
	"MCP 客户端配置":     {"MCP client configuration", "MCP 用戶端設定"},
	"MCP 客户端":       {"MCP client", "MCP 用戶端"},
	"复制配置":          {"Copy configuration", "複製設定"},
	"花纹":            {"Pattern", "花紋"},
	"主毛色":           {"Base", "主毛色"},
	"斑块色":           {"Markings", "斑塊色"},
	"点缀色":           {"Accent", "點綴色"},
	"左眼":            {"Left eye", "左眼"},
	"右眼（异瞳）":        {"Right eye", "右眼（異瞳）"},
	"从照片取色":         {"Colors from photo", "從照片取色"},
	"复制毛色码":         {"Copy coat code", "複製毛色碼"},
	"删除这只猫":         {"Delete cat", "刪除這隻貓"},
	"清空斑纹（%d）":      {"Clear marks (%d)", "清空斑紋（%d）"},
	"删除自定义猫":        {"Delete custom cat", "刪除自訂貓"},
	"取消":            {"Cancel", "取消"},
	"删除":            {"Delete", "刪除"},
	"纯色":            {"Solid", "純色"},
	"双色":            {"Bicolor", "雙色"},
	"虎斑":            {"Tabby", "虎斑"},
	"三花":            {"Calico", "三花"},
	"跟随系统":          {"System", "跟隨系統"},
	"永不睡眠":          {"Never", "永不睡眠"},
	"1 分钟":          {"1 min", "1 分鐘"}, "3 分钟": {"3 min", "3 分鐘"},
	"5 分钟": {"5 min", "5 分鐘"}, "10 分钟": {"10 min", "10 分鐘"},
	"15 分钟": {"15 min", "15 分鐘"}, "30 分钟": {"30 min", "30 分鐘"},
	"65% 紧凑": {"65% compact", "65% 緊湊"}, "98 键紧凑": {"98 compact", "98 鍵緊湊"}, "104 全键盘": {"104 full", "104 全鍵盤"},
	"绿幕（#00FF00）":  {"Green (#00FF00)", "綠幕（#00FF00）"},
	"蓝幕（#0000FF）":  {"Blue (#0000FF)", "藍幕（#0000FF）"},
	"品红幕（#FF00FF）": {"Magenta (#FF00FF)", "洋紅幕（#FF00FF）"},
	"奶牛猫":          {"Tuxedo", "乳牛貓"}, "橘猫": {"Orange", "橘貓"}, "狸花猫": {"Tabby", "狸花貓"},
	"三花猫": {"Calico", "三花貓"}, "暹罗猫": {"Siamese", "暹羅貓"}, "黑猫": {"Black", "黑貓"},
	"白猫": {"White", "白貓"}, "蓝灰猫": {"Blue gray", "藍灰貓"}, "灰白猫": {"Gray and white", "灰白貓"},
	"橘白猫": {"Orange and white", "橘白貓"}, "玳瑁猫": {"Tortoiseshell", "玳瑁貓"}, "奶油猫": {"Cream", "奶油貓"}, "银渐层": {"Silver", "銀漸層"},
	"配置文件位置：":    {"Configuration file: ", "設定檔位置："},
	"名称":         {"Name", "名稱"},
	"粘贴毛色码 JSON": {"Paste coat code JSON", "貼上毛色碼 JSON"},
	"例如：起来喝口水、活动一下": {"For example: Drink water and stretch", "例如：起來喝水、活動一下"},
	"显示 / 隐藏宠物":     {"Show / hide pet", "顯示 / 隱藏寵物"},
	"锁定宠物鼠标穿透":      {"Lock pet mouse pass-through", "鎖定寵物滑鼠穿透"},
}

func mascotText(language, text string) string {
	if language == "auto" || language == "" {
		locale, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultUILanguage").Call()
		switch locale {
		case 0x0804, 0x1004:
			language = "zh-CN"
		case 0x0404, 0x0c04, 0x1404:
			language = "zh-TW"
		default:
			language = "en"
		}
	}
	language = strings.ToLower(language)
	if translated, ok := mascotTranslations[text]; ok {
		if strings.HasPrefix(language, "zh") {
			if strings.Contains(language, "hant") || strings.Contains(language, "tw") || strings.Contains(language, "hk") {
				return translated[1]
			}
			return text
		}
		return translated[0]
	}
	return text
}

func (s *settings) mascotText(text string) string { return mascotText(s.mascotSettings.Language, text) }

func (s *settings) mascotChoices(choices []choice) []choice {
	result := append([]choice(nil), choices...)
	for index := range result {
		result[index].Name = s.mascotText(result[index].Name)
	}
	return result
}

func (s *settings) settingItem(id string) settingItem {
	item := setting(id)
	if strings.HasPrefix(id, "mascot/") {
		item.Title = s.mascotText(item.Title)
		item.Description = s.mascotText(item.Description)
	}
	return item
}
