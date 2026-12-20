package main

// 语音个人词典与替换规则（V03）+ 语音 AI 后处理（润色、翻译、选区改写）。
// AI 网络检测与模型拉取通过一次性子进程（--voice-ai-models / --voice-ai-test）在后台执行，
// 密钥通过 Windows DPAPI 仅加密保存在本机，绝不进入配置明文、备份或同步。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/egoist/mygo/ui"
)

var voiceAiProviderChoices = []choice{
	{"openai", "OpenAI"},
	{"deepseek", "DeepSeek"},
	{"siliconflow", "硅基流动"},
	{"dashscope", "阿里云百炼"},
	{"zhipu", "智谱清言"},
	{"kimi", "Kimi（月之暗面）"},
	{"volcengine", "火山方舟"},
	{"gemini", "Google Gemini"},
	{"groq", "Groq"},
	{"openrouter", "OpenRouter"},
	{"ollama", "本机 Ollama"},
	{"custom", "自定义 OpenAI 兼容接口"},
}

var voiceAiPresetChoices = []choice{
	{"proofread", "校对（默认）"},
	{"punctuation", "只加标点"},
	{"formal", "书面语"},
	{"chat", "口语聊天"},
	{"translate", "中英互译"},
	{"prompt", "提示词优化"},
	{"intent", "意图整理"},
	{"notes", "要点纪要"},
	{"custom", "自定义预设"},
}

var voiceAiAppPresetChoices = append([]choice{{"off", "关闭 AI"}}, voiceAiPresetChoices...)

func voiceAiProviderDefaultURL(id string) string {
	switch id {
	case "deepseek":
		return "https://api.deepseek.com/v1"
	case "siliconflow":
		return "https://api.siliconflow.cn/v1"
	case "dashscope":
		return "https://dashscope.aliyuncs.com/compatible-mode/v1"
	case "zhipu":
		return "https://open.bigmodel.cn/api/paas/v4"
	case "kimi":
		return "https://api.moonshot.cn/v1"
	case "volcengine":
		return "https://ark.cn-beijing.volces.com/api/v3"
	case "gemini":
		return "https://generativelanguage.googleapis.com/v1beta/openai"
	case "groq":
		return "https://api.groq.com/openai/v1"
	case "openrouter":
		return "https://openrouter.ai/api/v1"
	case "ollama":
		return "http://127.0.0.1:11434/v1"
	case "custom":
		return "https://your-endpoint/v1"
	default:
		return "https://api.openai.com/v1"
	}
}

func voiceAiProviderDefaultModel(id string) string {
	switch id {
	case "deepseek":
		return "deepseek-chat"
	case "siliconflow":
		return "Qwen/Qwen2.5-7B-Instruct"
	case "dashscope":
		return "qwen-plus"
	case "zhipu":
		return "glm-4.5-air"
	case "kimi":
		return "moonshot-v1-8k"
	case "volcengine":
		return "doubao-1-5-lite-32k-250115"
	case "gemini":
		return "gemini-2.5-flash"
	case "groq":
		return "llama-3.3-70b-versatile"
	case "openrouter":
		return "openai/gpt-4.1-mini"
	case "ollama":
		return "qwen2.5:7b"
	case "custom":
		return "填写模型名"
	default:
		return "gpt-4.1-mini"
	}
}

func (s *settings) loadVoiceVocabulary() {
	if s.voiceVocabLoaded || s.voiceVocabLoading || s.backend == nil {
		return
	}
	s.voiceVocabLoading = true
	s.background(func() func() {
		resp, err := s.backend.Call(op("get_voice_vocabulary"))
		return func() {
			s.voiceVocabLoading = false
			if err == nil && resp.OK && resp.VoiceVocabulary != nil {
				s.voiceVocab = *resp.VoiceVocabulary
				s.voiceVocabLoaded = true
			}
		}
	})
}

func (s *settings) saveVoiceVocabulary(vocab VoiceVocabulary) {
	if vocab.Terms == nil {
		vocab.Terms = []VoiceTerm{}
	}
	if vocab.Rules == nil {
		vocab.Rules = []VoiceRule{}
	}
	s.voiceVocab = vocab
	if s.backend == nil {
		return
	}
	s.background(func() func() {
		resp, err := s.backend.Call(op("set_voice_vocabulary", "vocabulary", vocab))
		return func() {
			if err != nil {
				s.notice = "保存语音词典失败：" + err.Error()
			} else if !resp.OK {
				s.notice = "保存语音词典失败：" + resp.Error
			} else if resp.VoiceVocabulary != nil {
				s.voiceVocab = *resp.VoiceVocabulary
				s.voiceVocabLoaded = true
			}
		}
	})
}

func (s *settings) loadVoiceAiKeyStatus() {
	if s.voiceAiKeyLoaded || s.voiceAiKeyLoading || s.backend == nil {
		return
	}
	s.voiceAiKeyLoading = true
	s.background(func() func() {
		resp, err := s.backend.Call(op("get_voice_ai_key_status"))
		return func() {
			s.voiceAiKeyLoading = false
			if err == nil && resp.OK && resp.VoiceAiKey != nil {
				s.voiceAiKeyStatus = *resp.VoiceAiKey
				s.voiceAiKeyLoaded = true
			}
		}
	})
}

func (s *settings) saveVoiceAiKey(key string) {
	if s.backend == nil {
		return
	}
	s.background(func() func() {
		resp, err := s.backend.Call(op("set_voice_ai_key", "api_key", strings.TrimSpace(key)))
		return func() {
			if err != nil {
				s.notice = "保存 AI 密钥失败：" + err.Error()
			} else if !resp.OK {
				s.notice = "保存 AI 密钥失败：" + resp.Error
			} else if resp.VoiceAiKey != nil {
				s.voiceAiKeyStatus = *resp.VoiceAiKey
				s.voiceAiKeyLoaded = true
				s.voiceAiKeyDraft = ""
				if resp.VoiceAiKey.HasKey {
					s.notice = "AI 密钥已用 DPAPI 加密保存在本机"
				} else {
					s.notice = "已清除本机保存的 AI 密钥"
				}
			}
		}
	})
}

func (s *settings) buildVoiceAiJobJSON() []byte {
	baseURL := strings.TrimSpace(s.config.VoiceAiBaseURL)
	if baseURL == "" {
		baseURL = voiceAiProviderDefaultURL(s.config.VoiceAiProvider)
	}
	model := strings.TrimSpace(s.config.VoiceAiModel)
	if model == "" {
		model = voiceAiProviderDefaultModel(s.config.VoiceAiProvider)
	}
	payload := map[string]any{
		"provider":      s.config.VoiceAiProvider,
		"base_url":      baseURL,
		"model":         model,
		"api_mode":      s.config.VoiceAiApiMode,
		"api_key":       strings.TrimSpace(s.voiceAiKeyDraft),
		"preset":        s.config.VoiceAiPreset,
		"custom_prompt": s.config.VoiceAiCustomPrompt,
		"timeout_ms":    s.config.VoiceAiTimeoutMS,
		"max_tokens":    s.config.VoiceAiMaxTokens,
	}
	raw, _ := json.Marshal(payload)
	return raw
}

func (s *settings) fetchVoiceAiModels() {
	if s.voiceAiBusy {
		return
	}
	s.voiceAiBusy = true
	s.voiceAiTestNote = "正在获取模型列表"
	exe := serverExe(s.resources)
	input := s.buildVoiceAiJobJSON()
	s.background(func() func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "--voice-ai-models")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.Output()
		var parsed struct {
			OK     bool     `json:"ok"`
			Models []string `json:"models"`
			Error  string   `json:"error"`
		}
		if err == nil {
			_ = json.Unmarshal(out, &parsed)
		}
		return func() {
			s.voiceAiBusy = false
			if err != nil {
				s.voiceAiTestNote = "获取模型失败：" + err.Error()
			} else if !parsed.OK {
				s.voiceAiTestNote = parsed.Error
			} else {
				s.voiceAiModels = parsed.Models
				s.voiceAiTestNote = fmt.Sprintf("已获取 %d 个可用模型", len(parsed.Models))
			}
		}
	})
}

func (s *settings) testVoiceAiConnection() {
	if s.voiceAiBusy {
		return
	}
	s.voiceAiBusy = true
	s.voiceAiTestNote = "正在测试连接"
	exe := serverExe(s.resources)
	input := s.buildVoiceAiJobJSON()
	s.background(func() func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "--voice-ai-test")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.Output()
		var parsed struct {
			OK        bool   `json:"ok"`
			Text      string `json:"text"`
			Model     string `json:"model"`
			LatencyMS uint64 `json:"latency_ms"`
			Error     string `json:"error"`
		}
		if err == nil {
			_ = json.Unmarshal(out, &parsed)
		}
		return func() {
			s.voiceAiBusy = false
			if err != nil {
				s.voiceAiTestNote = "测试失败：" + err.Error()
			} else if !parsed.OK {
				s.voiceAiTestNote = parsed.Error
			} else {
				s.voiceAiTestNote = fmt.Sprintf("连接正常（%d ms，%s）：%s", parsed.LatencyMS, parsed.Model, parsed.Text)
			}
		}
	})
}

func (s *settings) voiceVocabularySection(c *ui.Context) {
	section(c, "个人词典与替换规则", func() {
		s.settingBlock(c, "voice/个人词典", func() {
			subContent(c, func() {
				caption(c, "语音识别后按最长匹配自动纠正专有名词，同时作为 AI 润色的术语表")
				addTerm := func() {
					term := strings.TrimSpace(s.newVoiceTerm)
					if term == "" {
						return
					}
					var aliases []string
					for _, part := range strings.FieldsFunc(s.newVoiceAliases, func(r rune) bool {
						return r == ',' || r == '，' || r == ';' || r == '；'
					}) {
						if trimmed := strings.TrimSpace(part); trimmed != "" {
							aliases = append(aliases, trimmed)
						}
					}
					vocab := s.voiceVocab
					vocab.Terms = append(append([]VoiceTerm(nil), vocab.Terms...), VoiceTerm{Term: term, Aliases: aliases})
					s.newVoiceTerm, s.newVoiceAliases = "", ""
					s.saveVoiceVocabulary(vocab)
				}
				ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
					settingInput(c, &s.newVoiceTerm).Label("正确写法").Placeholder("正确写法，例如 GitHub").Width(160).Shrink(1).OnSubmit(addTerm)
					settingInput(c, &s.newVoiceAliases).Label("常见误识别").Placeholder("常见误识别，逗号分隔，例如 给哈布, git hub").Grow(1).Basis(200).MinWidth(140).Shrink(1).OnSubmit(addTerm)
					if actionButton(c, "添加词条").Clicked() {
						addTerm()
					}
				})
				removeTerm := -1
				if len(s.voiceVocab.Terms) > 0 {
					p := colors(c)
					ui.Column(c).FillWidth().Gap(1).Dividers(1, p.border).Children(func() {
						for i, entry := range s.voiceVocab.Terms {
							desc := "标准拼写"
							if len(entry.Aliases) > 0 {
								desc = "纠正：" + strings.Join(entry.Aliases, "、")
							}
							row(c, entry.Term, desc, func() {
								if actionButton(c, "删除").Label("删除语音词条 " + entry.Term).Clicked() {
									removeTerm = i
								}
							})
						}
					})
				}
				if removeTerm >= 0 {
					vocab := s.voiceVocab
					vocab.Terms = append(append([]VoiceTerm(nil), vocab.Terms[:removeTerm]...), vocab.Terms[removeTerm+1:]...)
					s.saveVoiceVocabulary(vocab)
				}
			})
		})
		s.settingBlock(c, "voice/替换规则", func() {
			subContent(c, func() {
				caption(c, "按顺序执行字面或正则替换；无效正则会自动跳过")
				addRule := func() {
					if s.newVoiceRulePattern == "" {
						return
					}
					vocab := s.voiceVocab
					vocab.Rules = append(append([]VoiceRule(nil), vocab.Rules...), VoiceRule{
						Pattern:     s.newVoiceRulePattern,
						Replacement: s.newVoiceRuleReplacement,
						Regex:       s.newVoiceRuleRegex,
						Enabled:     true,
					})
					s.newVoiceRulePattern, s.newVoiceRuleReplacement, s.newVoiceRuleRegex = "", "", false
					s.saveVoiceVocabulary(vocab)
				}
				ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
					settingInput(c, &s.newVoiceRulePattern).Label("查找内容").Placeholder("查找文本或正则").Width(160).Shrink(1).OnSubmit(addRule)
					settingInput(c, &s.newVoiceRuleReplacement).Label("替换为").Placeholder("替换为").Width(140).Shrink(1).OnSubmit(addRule)
					checkbox(c, &s.newVoiceRuleRegex, "正则")
					if actionButton(c, "添加规则").Clicked() {
						addRule()
					}
				})
				removeRule := -1
				if len(s.voiceVocab.Rules) > 0 {
					p := colors(c)
					ui.Column(c).FillWidth().Gap(1).Dividers(1, p.border).Children(func() {
						for i, rule := range s.voiceVocab.Rules {
							kind := "字面"
							if rule.Regex {
								kind = "正则"
							}
							row(c, rule.Pattern+" → "+rule.Replacement, kind, func() {
								if actionButton(c, "删除").Label("删除替换规则 " + rule.Pattern).Clicked() {
									removeRule = i
								}
							})
						}
					})
				}
				if removeRule >= 0 {
					vocab := s.voiceVocab
					vocab.Rules = append(append([]VoiceRule(nil), vocab.Rules[:removeRule]...), vocab.Rules[removeRule+1:]...)
					s.saveVoiceVocabulary(vocab)
				}
			})
		})
	})
}

func (s *settings) voiceAiSection(c *ui.Context) {
	changed := false
	showSub := s.config.VoiceAiEnabled ||
		s.showSetting("voice/AI 服务商") ||
		s.showSetting("voice/AI 接口地址") ||
		s.showSetting("voice/AI 密钥") ||
		s.showSetting("voice/AI 模型") ||
		s.showSetting("voice/AI 预设") ||
		s.showSetting("voice/自定义 AI 提示词") ||
		s.showSetting("voice/AI 接口形态") ||
		s.showSetting("voice/附带当前程序名") ||
		s.showSetting("voice/附带窗口标题") ||
		s.showSetting("voice/选区语音改写") ||
		s.showSetting("voice/选区 AI 快捷键") ||
		s.showSetting("voice/按应用 AI 规则")

	section(c, "AI 润色与翻译", func() {
		settingGroup(c, func() {
			changed = s.settingSwitch(c, "voice/AI 后处理", false, &s.config.VoiceAiEnabled) || changed
		}, showSub, func() {
			s.settingSubRow(c, "voice/AI 服务商", func() {
				if choose(c, "AI 服务商", voiceAiProviderChoices, &s.config.VoiceAiProvider, 220) {
					s.voiceAiModels = nil
					changed = true
				}
			})
			s.settingSubRow(c, "voice/AI 接口地址", func() {
				if settingInput(c, &s.config.VoiceAiBaseURL).Label("AI 接口地址").Placeholder(voiceAiProviderDefaultURL(s.config.VoiceAiProvider)).Width(280).MaxWidthPercent(100).Shrink(1).Changed() {
					s.scheduleSaveConfig()
				}
			})
			s.settingBlock(c, "voice/AI 密钥", func() {
				subContent(c, func() {
					ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
						if s.voiceAiKeyStatus.HasKey {
							statusPill(c, "已加密保存 "+s.voiceAiKeyStatus.Masked, pillActive)
						} else {
							statusPill(c, "未设置密钥", pillNeutral)
						}
						settingInput(c, &s.voiceAiKeyDraft).Label("AI API 密钥").Placeholder("输入新的 API Key（本机 Ollama 可留空）").Password().Grow(1).Basis(220).MinWidth(160).Shrink(1)
						if actionButton(c, "保存密钥").Disabled(strings.TrimSpace(s.voiceAiKeyDraft) == "").Clicked() {
							s.saveVoiceAiKey(s.voiceAiKeyDraft)
						}
						if s.voiceAiKeyStatus.HasKey && actionButton(c, "清除密钥").Clicked() {
							s.saveVoiceAiKey("")
						}
					})
					caption(c, "仅用 Windows DPAPI 加密保存在本机，不写入配置明文，也不随备份或云同步上传")
				})
			})
			s.settingBlock(c, "voice/AI 模型", func() {
				subContent(c, func() {
					ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
						if settingInput(c, &s.config.VoiceAiModel).Label("AI 模型名").Placeholder(voiceAiProviderDefaultModel(s.config.VoiceAiProvider)).Grow(1).Basis(200).MinWidth(150).Shrink(1).Changed() {
							s.scheduleSaveConfig()
						}
						if len(s.voiceAiModels) > 0 {
							selected := s.config.VoiceAiModel
							if settingSelect(c, &selected, s.voiceAiModels).Label("已拉取模型").Width(200).Shrink(1).Changed() {
								s.config.VoiceAiModel = selected
								changed = true
							}
						}
						if actionButton(c, "获取模型").Disabled(s.voiceAiBusy).Clicked() {
							s.fetchVoiceAiModels()
						}
						if actionButton(c, "测试连接").Disabled(s.voiceAiBusy).Clicked() {
							s.testVoiceAiConnection()
						}
					})
					if s.voiceAiTestNote != "" {
						caption(c, s.voiceAiTestNote)
					}
				})
			})
			s.settingSubRow(c, "voice/AI 预设", func() {
				changed = choose(c, "AI 预设", voiceAiPresetChoices, &s.config.VoiceAiPreset, 180) || changed
			})
			if s.config.VoiceAiPreset == "custom" || s.showSetting("voice/自定义 AI 提示词") {
				s.settingBlock(c, "voice/自定义 AI 提示词", func() {
					subContent(c, func() {
						if settingInput(c, &s.config.VoiceAiCustomPrompt).Label("自定义 AI 提示词").Placeholder("例如：将口语改写成简洁礼貌的英文邮件").FillWidth().Changed() {
							s.scheduleSaveConfig()
						}
					})
				})
			}
			s.settingSubRow(c, "voice/AI 接口形态", func() {
				mode := 0
				if s.config.VoiceAiApiMode == "responses" {
					mode = 1
				}
				if settingSegments(c, &mode, "Chat Completions", "Responses API").Label("AI 接口形态").Changed() {
					if mode == 1 {
						s.config.VoiceAiApiMode = "responses"
					} else {
						s.config.VoiceAiApiMode = "chat"
					}
					changed = true
				}
			})
			changed = s.settingSwitch(c, "voice/附带当前程序名", true, &s.config.VoiceAiSendAppName) || changed
			changed = s.settingSwitch(c, "voice/附带窗口标题", true, &s.config.VoiceAiSendWindowTitle) || changed
			changed = s.settingSwitch(c, "voice/选区语音改写", true, &s.config.VoiceAiSelectionEdit) || changed
			items := s.shortcutSettings()
			width := shortcutSelectWidth(c, items)
			for _, item := range items {
				if item.id == aiEditShortcut {
					s.settingSubRow(c, "voice/选区 AI 快捷键", func() { s.shortcutControl(c, item, width) })
				}
			}
			s.settingBlock(c, "voice/按应用 AI 规则", func() {
				subContent(c, func() {
					caption(c, "为不同软件单独选择润色预设、附加场景说明或关闭 AI")
					s.appPickerBar(c, &s.newVoiceAiApp, func(app string) bool {
						for _, rule := range s.config.VoiceAiAppRules {
							if rule.App == app {
								return true
							}
						}
						return false
					}, nil)
					if s.newVoiceAiPreset == "" {
						s.newVoiceAiPreset = "chat"
					}
					addAiRule := func() {
						app, ok := normalizePresetApp(s.newVoiceAiApp)
						if !ok {
							s.notice = "请输入有效的程序名"
							return
						}
						rule := VoiceAiAppRule{
							App:         app,
							Preset:      s.newVoiceAiPreset,
							Instruction: strings.TrimSpace(s.newVoiceAiInstruction),
						}
						rules := append([]VoiceAiAppRule(nil), s.config.VoiceAiAppRules...)
						replaced := false
						for i := range rules {
							if rules[i].App == app {
								rules[i] = rule
								replaced = true
								break
							}
						}
						if !replaced {
							rules = append(rules, rule)
						}
						s.config.VoiceAiAppRules = rules
						s.newVoiceAiApp, s.newVoiceAiInstruction = "", ""
						s.saveConfig()
					}
					ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
						settingInput(c, &s.newVoiceAiApp).Label("应用名").Placeholder("程序名，例如 wechat.exe").Width(160).Shrink(1).OnSubmit(addAiRule)
						choose(c, "应用 AI 预设", voiceAiAppPresetChoices, &s.newVoiceAiPreset, 140)
						settingInput(c, &s.newVoiceAiInstruction).Label("场景说明").Placeholder("可选附加要求").Grow(1).Basis(160).MinWidth(120).Shrink(1).OnSubmit(addAiRule)
						if actionButton(c, "添加 / 更新").Label("添加应用 AI 规则").Clicked() {
							addAiRule()
						}
					})
					removeIdx := -1
					if len(s.config.VoiceAiAppRules) > 0 {
						p := colors(c)
						ui.Column(c).FillWidth().Gap(1).Dividers(1, p.border).Children(func() {
							for i, rule := range s.config.VoiceAiAppRules {
								desc := nameOf(voiceAiAppPresetChoices, rule.Preset)
								if rule.Instruction != "" {
									desc += "；" + rule.Instruction
								}
								row(c, rule.App, desc, func() {
									if actionButton(c, "删除").Label("删除应用 AI 规则 " + rule.App).Clicked() {
										removeIdx = i
									}
								})
							}
						})
					}
					if removeIdx >= 0 {
						rules := append([]VoiceAiAppRule(nil), s.config.VoiceAiAppRules[:removeIdx]...)
						rules = append(rules, s.config.VoiceAiAppRules[removeIdx+1:]...)
						s.config.VoiceAiAppRules = rules
						s.saveConfig()
					}
				})
			})
		})
	})
	if changed {
		s.saveConfig()
	}
}
