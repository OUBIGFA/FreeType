package main

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

func TestStatsOverviewAlignsEqualColumnsAcrossWidths(t *testing.T) {
	s, _ := newTestSettings()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.Local)
	m := typingMetrics{
		todayChars: 12345, totalChars: 67890, todayActive: 120000, totalActive: 180000,
		todaySpeed: 75, averageSpeed: 70, averagePerDay: 33945, recordedDays: 2,
		streak: 2, longestStreak: 5, bestDay: "2026-11-24", bestChars: 12345,
		fastestDay: "2026-11-24", fastestSpeed: 75,
	}
	view := ui.NewTester(func(c *ui.Context) { s.statsOverview(c, m, now) }, 708, 360)
	for _, width := range []int{488, 708, 860, 708} {
		view.SetSize(width, 360)
		pairs := [][2]string{{"今日输入", "今日速度"}, {"累计输入", "平均速度"}, {"今日活跃", "连续天数"}}
		var xs []float32
		for _, pair := range pairs {
			top, topOK := view.Find(pair[0])
			bottom, bottomOK := view.Find(pair[1])
			if !topOK || !bottomOK {
				t.Fatalf("Overview must retain %s and %s at width %d", pair[0], pair[1], width)
			}
			if math.Abs(float64(top.X-bottom.X)) > 1 {
				t.Errorf("Overview columns misaligned at width %d: %s.X=%.1f %s.X=%.1f", width, pair[0], top.X, pair[1], bottom.X)
			}
			xs = append(xs, top.X)
		}
		gap1, gap2 := xs[1]-xs[0], xs[2]-xs[1]
		if math.Abs(float64(gap1-gap2)) > 2 {
			t.Errorf("Overview columns must stay equal width at width %d: xs=%v", width, xs)
		}
		lastVal, lastOK := view.Find("2 分钟")
		if !lastOK || lastVal.X+lastVal.W > float32(width) {
			t.Errorf("Overview third column overflows width %d: %+v", width, lastVal)
		}
	}
}

func TestStatsFormatCountAndDayLabel(t *testing.T) {
	for _, tc := range []struct {
		n    uint64
		want string
	}{{0, "0"}, {999, "999"}, {1000, "1,000"}, {12345, "12,345"}, {1234567, "1,234,567"}} {
		if got := formatCount(tc.n); got != tc.want {
			t.Errorf("formatCount(%d)=%q, want %q", tc.n, got, tc.want)
		}
	}
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.Local)
	if got := statsDayLabel("2026-11-24", now); got != "11月24日" {
		t.Errorf("same-year statsDayLabel=%q, want 11月24日", got)
	}
	if got := statsDayLabel("2025-12-31", now); got != "2025-12-31" {
		t.Errorf("cross-year statsDayLabel=%q, want 2025-12-31", got)
	}
	if got := statsDayLabel("bad-date", now); got != "bad-date" {
		t.Errorf("invalid statsDayLabel=%q, want bad-date", got)
	}
}

func TestPhysicalKeyboardFillsWidthWithoutChangingKeyProportions(t *testing.T) {
	view := ui.NewTester(func(c *ui.Context) { statsKeyboard(c, nil) }, 688, 700)
	for _, width := range []int{688, 820, 688} {
		view.SetSize(width, 700)
		first, firstOK := view.Find("键位：Esc")
		last, lastOK := view.Find("键位：Backspace")
		letter, letterOK := view.Find("键位：A")
		if !firstOK || !lastOK || !letterOK {
			t.Fatal("Keyboard must retain its outside keys and letter keys")
		}
		left, right := first.X, float32(width)-last.X-last.W
		if math.Abs(float64(left-right)) > 2 {
			t.Errorf("Keyboard leaves unequal margins after resizing to %d: left=%.1f right=%.1f", width, left, right)
		}
		// The original 36-by-38 letter key must grow in both dimensions together.
		if letter.W <= 36 || letter.H <= 38 || math.Abs(float64(letter.W/letter.H-36.0/38.0)) > .01 {
			t.Errorf("Keyboard must grow uniformly at width %d: %+v", width, letter)
		}
		if view.FramePending() {
			t.Fatal("Keyboard resize must settle without requesting frames continuously")
		}
	}
	view.SetSize(448, 700)
	letter, _ := view.Find("键位：A")
	if letter.W != 36 || letter.H != 38 {
		t.Fatalf("Narrow windows must keep the original readable key size: %+v", letter)
	}
	view.Scroll(220, letter.Y+letter.H/2, 10000, 0)
	last, ok := view.Find("键位：F12")
	if !ok || last.X < 0 || last.X+last.W > 448 {
		t.Fatalf("Narrow keyboard must scroll to the final key: %+v", last)
	}
}

func TestPhysicalKeyboardKeepsLongKeysAndExtendedKeyCounts(t *testing.T) {
	keys := map[int]uint64{0x1e: 12, 0x39: 80, 0x0e: 4, 0x1c: 7, 0x11c: 3, 0x14b: 2}
	for _, dark := range []bool{false, true} {
		view := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Background(colors(c).card).Children(func() { statsKeyboard(c, keys) })
		}, 720, 560)
		view.SetDark(dark)
		view.Frame()
		for _, label := range []string{"Esc", "F12", "Tab", "Caps Lock", "Backspace", "Enter", "Space", "Shift", "Ctrl"} {
			if !view.HasText(label) {
				t.Errorf("physical keyboard is missing %s", label)
			}
		}
		letter, ok := view.Find("键位：A")
		space, spaceOK := view.Find("键位：Space")
		if !ok || !spaceOK || space.W < letter.W*5 || space.Y <= letter.Y {
			t.Fatalf("keyboard lost the physical size or position of Space: letter=%+v space=%+v", letter, space)
		}
		for _, text := range []string{"共 108 次按键 · 6 个键位", "小键盘回车", "左箭头", "3 次", "2 次"} {
			if !view.HasText(text) {
				t.Errorf("missing count or extended key: %s", text)
			}
		}
		saveUIFrame(t, fmt.Sprintf("physical-keyboard-dark-%v", dark), view)
	}
}

func TestStatsViewsReuseUpstreamOverviewAndBreakdowns(t *testing.T) {
	s, _ := newTestSettings()
	s.resources = "resources"
	s.page, s.config.TypingStats = "stats", true
	now := time.Now()
	s.stats = map[string]typingDay{
		now.Format(time.DateOnly): {Characters: [5]uint64{120, 30, 10, 5, 2}, ActiveMS: 120000,
			Keys: map[int]uint64{0x1e: 12, 0x39: 80}, Candidates: [11]uint64{8, 2}, Hours: [24]uint64{6: 167}},
		now.AddDate(0, 0, -1).Format(time.DateOnly): {Characters: [5]uint64{60}, ActiveMS: 60000},
	}
	view := ui.NewTester(s.view, 1000, 1800)
	for _, label := range []string{"今日输入", "累计输入", "今日活跃", "今日速度", "平均速度", "连续天数"} {
		if !view.HasText(label) {
			t.Fatalf("missing upstream overview metric: %s", label)
		}
	}
	for _, item := range []struct{ tab, expected string }{{"按键", "今日物理键位"}, {"趋势", "每日趋势 · 近 30 天"}, {"类型", "字符类型"}, {"候选", "候选命中位置"}} {
		if err := view.Click(item.tab); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if !view.HasText(item.expected) {
			t.Fatalf("missing upstream breakdown: %s", item.expected)
		}
		saveUIFrame(t, "stats-upstream-"+item.tab, view)
	}
	s.statsTab = 0
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 1.5} {
			view.SetSize(780, 1600)
			view.SetDark(dark)
			view.SetPreferences(ui.Preferences{TextScale: scale})
			view.Frame()
			for _, label := range []string{"今日输入", "累计输入", "今日活跃", "今日速度", "平均速度", "连续天数"} {
				bounds, ok := view.Find(label)
				if !ok || bounds.X < 0 || bounds.X+bounds.W > 780 {
					t.Fatalf("statistics metric clipped at text scale %v: %s %+v", scale, label, bounds)
				}
			}
			saveUIFrame(t, fmt.Sprintf("stats-minimum-dark-%v-scale-%.1f", dark, scale), view)
		}
	}
}

func TestUpstreamMetricsKeepInactiveDaysOutOfSpeedAndFillTrendGaps(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
	days := map[string]typingDay{
		"2026-11-18": {Characters: [5]uint64{40, 20}, ActiveMS: 60000},
		"2026-11-19": {Characters: [5]uint64{600}, ActiveMS: 0},
	}
	m := statsMetrics(days, now)
	if m.totalChars != 660 || m.averageSpeed != 60 || m.averagePerDay != 330 || m.streak != 2 || m.longestStreak != 2 || m.fastestDay != "2026-11-18" {
		t.Fatalf("statistics diverged from upstream's speed and calendar rules: %+v", m)
	}
	_, values := statsRecentDays(days, now, 4)
	if fmt.Sprint(values) != "[0 60 600 0]" {
		t.Fatalf("missing dates must stay zero: %v", values)
	}
	for _, sample := range []struct {
		count, max uint64
		want       int
	}{{0, 100, 0}, {1, 100, 1}, {25, 100, 1}, {26, 100, 2}, {75, 100, 3}, {76, 100, 4}, {1, 3, 2}, {2, 3, 3}} {
		if got := keyboardHeatLevel(sample.count, sample.max); got != sample.want {
			t.Errorf("heat(%d,%d)=%d, want %d", sample.count, sample.max, got, sample.want)
		}
	}
}

func TestPhysicalKeyboardEmptyAndLargeTextRemainReadable(t *testing.T) {
	for _, width := range []int{448, 688} {
		view := ui.NewTester(func(c *ui.Context) { statsKeyboard(c, nil) }, width, 680)
		view.SetPreferences(ui.Preferences{TextScale: 1.5})
		view.Frame()
		if !view.HasText("暂无按键记录") || !view.HasText("Space") {
			t.Fatal("an empty day must keep the keyboard and explain the zero counts")
		}
		saveUIFrame(t, fmt.Sprintf("physical-keyboard-empty-%d", width), view)
	}
}

func TestStatsTrendBarsRenderVisiblePixels(t *testing.T) {
	view := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(colors(c).card).Children(func() {
			statsTrend(c, []string{"12月1日", "12月2日"}, []uint64{60, 167}, "字符")
		})
	}, 1000, 400)
	view.Frame()
	plot, ok := view.Find("输入趋势图")
	if !ok {
		t.Fatal("缺少输入趋势图")
	}
	barArea := ui.Rect{X: plot.X, Y: plot.Y, W: plot.W, H: max(1, plot.H-4)}
	if pixels := visiblePixels(view, barArea, ui.Hex("#ffffff")); pixels < 100 {
		t.Fatalf("趋势柱状图必须渲染出可见柱子，实际非背景像素=%d plot=%+v", pixels, plot)
	}
}
