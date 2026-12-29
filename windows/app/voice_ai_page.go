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

	"github.com/oubigfa/freetype/windows/app/internal/ui"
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
				s.clearRevealedAiKeys()
				if resp.VoiceAiKey.HasKey {
					s.notice = "AI 密钥已用 DPAPI 加密保存在本机"
				} else {
					s.notice = "已清除本机保存的 AI 密钥"
				}
			}
		}
	})
}

func (s *settings) clearRevealedAiKeys() {
	s.revealedAiKeys = nil
	s.voiceAiKeyDraftVisible = false
}

func (s *settings) upsertVoiceAiKey(id, label, provider, apiKey string, enabled bool) {
	if s.backend == nil {
		return
	}
	s.background(func() func() {
		resp, err := s.backend.Call(op(
			"upsert_voice_ai_key",
			"id", strings.TrimSpace(id),
			"label", strings.TrimSpace(label),
			"provider", strings.TrimSpace(provider),
			"api_key", strings.TrimSpace(apiKey),
			"enabled", enabled,
		))
		return func() {
			if err != nil {
				s.notice = "保存 AI 密钥失败：" + err.Error()
			} else if !resp.OK {
				s.notice = "保存 AI 密钥失败：" + resp.Error
			} else if resp.VoiceAiKey != nil {
				s.voiceAiKeyStatus = *resp.VoiceAiKey
				s.voiceAiKeyLoaded = true
				if id == "" {
					s.voiceAiKeyDraft = ""
					s.voiceAiKeyLabel = ""
					s.voiceAiKeyDraftVisible = false
					s.notice = fmt.Sprintf("已加密保存密钥（当前共 %d 个）", len(resp.VoiceAiKey.Keys))
				}
			}
		}
	})
}

func (s *settings) deleteVoiceAiKey(id string) {
	if s.backend == nil {
		return
	}
	s.background(func() func() {
		resp, err := s.backend.Call(op("delete_voice_ai_key", "id", strings.TrimSpace(id)))
		return func() {
			if err != nil {
				s.notice = "删除 AI 密钥失败：" + err.Error()
			} else if !resp.OK {
				s.notice = "删除 AI 密钥失败：" + resp.Error
			} else if resp.VoiceAiKey != nil {
				s.voiceAiKeyStatus = *resp.VoiceAiKey
				s.voiceAiKeyLoaded = true
				if id == "" {
					s.clearRevealedAiKeys()
					s.notice = "已清除全部 AI 密钥"
				} else {
					delete(s.revealedAiKeys, id)
					s.notice = "已删除所选 AI 密钥"
				}
			}
		}
	})
}

func (s *settings) revealVoiceAiKey(id string, andCopy bool) {
	if s.revealedAiKeys != nil {
		if existing, ok := s.revealedAiKeys[id]; ok {
			if andCopy {
				s.copyVoiceAiPlainKey(existing)
				return
			}
			delete(s.revealedAiKeys, id)
			return
		}
	}
	if s.backend == nil {
		return
	}
	s.background(func() func() {
		resp, err := s.backend.Call(op("reveal_voice_ai_key", "id", strings.TrimSpace(id)))
		return func() {
			if err != nil {
				s.notice = "读取 AI 密钥失败：" + err.Error()
			} else if !resp.OK {
				s.notice = "读取 AI 密钥失败：" + resp.Error
			} else {
				if andCopy {
					s.copyVoiceAiPlainKey(resp.VoiceAiRevealedKey)
				} else {
					if s.revealedAiKeys == nil {
						s.revealedAiKeys = map[string]string{}
					}
					s.revealedAiKeys[id] = resp.VoiceAiRevealedKey
				}
			}
		}
	})
}

func (s *settings) copyVoiceAiPlainKey(plain string) {
	if strings.TrimSpace(plain) == "" {
		s.notice = "密钥内容为空"
		return
	}
	if s.copyText == nil {
		s.notice = "当前环境不支持复制到剪贴板"
		return
	}
	if err := s.copyText(plain); err != nil {
		s.notice = "复制密钥失败：" + err.Error()
		return
	}
	s.notice = "已复制 AI 密钥到剪贴板"
}

func (s *settings) setVoiceAiKeyStrategy(strategy string) {
	if s.backend == nil {
		return
	}
	s.background(func() func() {
		resp, err := s.backend.Call(op("set_voice_ai_key_strategy", "strategy", strategy))
		return func() {
			if err != nil {
				s.notice = "保存密钥策略失败：" + err.Error()
			} else if !resp.OK {
				s.notice = "保存密钥策略失败：" + resp.Error
			} else if resp.VoiceAiKey != nil {
				s.voiceAiKeyStatus = *resp.VoiceAiKey
				s.voiceAiKeyLoaded = true
			}
		}
	})
}

func voiceAiKeyProviderLabel(provider string) string {
	if strings.TrimSpace(provider) == "" {
		return "全部通用"
	}
	return nameOf(voiceAiProviderChoices, provider)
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
				blockHeader(c, "个人词典", "语音识别后按最长匹配自动纠正专有名词，同时作为 AI 润色的术语表", false)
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
					q := strings.ToLower(strings.TrimSpace(s.voiceVocabQuery))
					shown := make([]int, 0, len(s.voiceVocab.Terms))
					for i, entry := range s.voiceVocab.Terms {
						joined := strings.Join(entry.Aliases, " ")
						if q == "" || strings.Contains(strings.ToLower(entry.Term), q) || strings.Contains(strings.ToLower(joined), q) {
							shown = append(shown, i)
						}
					}
					inlineListSearchBar(c, "搜索个人词典", "搜索词条或误识别写法", &s.voiceVocabQuery, len(shown), len(s.voiceVocab.Terms))
					if len(shown) == 0 {
						row(c, "没有匹配的词条", "换个关键词试试，或清空当前筛选", func() {
							if actionButton(c, "清空搜索").Clicked() {
								s.voiceVocabQuery = ""
							}
						})
					} else {
						ui.List(c, len(shown), func(k int) {
							i := shown[k]
							entry := s.voiceVocab.Terms[i]
							desc := "标准拼写"
							if len(entry.Aliases) > 0 {
								desc = "纠正：" + strings.Join(entry.Aliases, "、")
							}
							ui.Column(c).FillWidth().Children(func() {
								if k > 0 {
									inlineListDivider(c)
								}
								item := ui.Row(c)
								applyInlineListRowStyle(c, item, space2, subRowMin, false)
								item.Children(func() {
									ui.Column(c).Grow(1).Basis(0).MinWidth(0).Shrink(1).Gap(2).Children(func() {
										listText(c, entry.Term).FontWeight(500)
										caption(c, desc)
									})
									onIntent(c, item, func() {
										if miniAction(c, "删除").Label("删除语音词条 " + entry.Term).Clicked() {
											removeTerm = i
										}
									})
								})
							})
						}).MaxHeight(subRowMin * 5)
					}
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
				blockHeader(c, "替换规则", "按顺序执行字面或正则替换；无效正则自动跳过", false)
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
					q := strings.ToLower(strings.TrimSpace(s.voiceRulesQuery))
					shown := make([]int, 0, len(s.voiceVocab.Rules))
					for i, rule := range s.voiceVocab.Rules {
						if q == "" || strings.Contains(strings.ToLower(rule.Pattern), q) || strings.Contains(strings.ToLower(rule.Replacement), q) {
							shown = append(shown, i)
						}
					}
					inlineListSearchBar(c, "搜索替换规则", "搜索查找内容或替换结果", &s.voiceRulesQuery, len(shown), len(s.voiceVocab.Rules))
					if len(shown) == 0 {
						row(c, "没有匹配的替换规则", "换个关键词试试，或清空当前筛选", func() {
							if actionButton(c, "清空搜索").Clicked() {
								s.voiceRulesQuery = ""
							}
						})
					} else {
						ui.List(c, len(shown), func(k int) {
							i := shown[k]
							rule := s.voiceVocab.Rules[i]
							kind := "字面"
							if rule.Regex {
								kind = "正则"
							}
							ui.Column(c).FillWidth().Children(func() {
								if k > 0 {
									inlineListDivider(c)
								}
								item := ui.Row(c)
								applyInlineListRowStyle(c, item, space2, subRowMin, false)
								item.Children(func() {
									ui.Column(c).Grow(1).Basis(0).MinWidth(0).Shrink(1).Gap(2).Children(func() {
										ui.Row(c).FillWidth().Gap(space2).AlignItems(ui.Center).Children(func() {
											listText(c, rule.Pattern+" → "+rule.Replacement).FontWeight(500).Shrink(1)
											statusPill(c, kind, pillNeutral)
										})
									})
									onIntent(c, item, func() {
										if miniAction(c, "删除").Label("删除替换规则 " + rule.Pattern).Clicked() {
											removeRule = i
										}
									})
								})
							})
						}).MaxHeight(subRowMin * 5)
					}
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
					keys := s.voiceAiKeyStatus.Keys
					if len(keys) == 0 && s.voiceAiKeyStatus.HasKey {
						keys = []VoiceAiKeyEntry{{
							ID:      "key-1",
							Label:   "默认密钥",
							Masked:  s.voiceAiKeyStatus.Masked,
							Enabled: true,
						}}
					}
					ui.Column(c).FillWidth().Gap(space1).Children(func() {
						ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
							ui.Text(c, "API 密钥").FontSize(textSize(c, fontBody)).FontWeight(400).LineHeight(1.4)
							if len(keys) > 0 {
								statusPill(c, fmt.Sprintf("已加密保存 %d 个", len(keys)), pillActive)
							} else {
								statusPill(c, "未设置密钥", pillNeutral)
							}
						})
						caption(c, "支持添加多个密钥并随时查看或复制；多密钥可自动故障切换或轮询均衡；仅用 Windows DPAPI 加密存在本机，不进同步或备份")
					})
					if s.voiceAiKeyScope == "" {
						s.voiceAiKeyScope = "current"
					}
					addKey := func() {
						if strings.TrimSpace(s.voiceAiKeyDraft) == "" {
							return
						}
						provider := s.config.VoiceAiProvider
						if s.voiceAiKeyScope == "all" {
							provider = ""
						}
						s.upsertVoiceAiKey("", s.voiceAiKeyLabel, provider, s.voiceAiKeyDraft, true)
					}
					ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
						keyInput := settingInput(c, &s.voiceAiKeyDraft).Label("AI API 密钥").Placeholder("输入 API Key，逗号或换行可批量添加").Grow(1).Basis(260).MinWidth(180).Shrink(1).OnSubmit(addKey)
						if !s.voiceAiKeyDraftVisible {
							keyInput.Password()
						}
						toggleLabel := "显示"
						if s.voiceAiKeyDraftVisible {
							toggleLabel = "隐藏"
						}
						if actionButton(c, toggleLabel).Label(toggleLabel + "待保存密钥").Clicked() {
							s.voiceAiKeyDraftVisible = !s.voiceAiKeyDraftVisible
						}
						if primaryAction(c, "添加密钥").Disabled(strings.TrimSpace(s.voiceAiKeyDraft) == "").Clicked() {
							addKey()
						}
					})
					ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
						settingInput(c, &s.voiceAiKeyLabel).Label("密钥备注").Placeholder("可选备注，例如 主账号").Width(180).MaxWidthPercent(100).Shrink(1).OnSubmit(addKey)
						scopeChoices := []choice{
							{"current", "仅 " + nameOf(voiceAiProviderChoices, s.config.VoiceAiProvider)},
							{"all", "全部通用"},
						}
						choose(c, "密钥适用范围", scopeChoices, &s.voiceAiKeyScope, 150)
					})
					if len(keys) >= 2 {
						ui.Row(c).FillWidth().Gap(space3).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							caption(c, "多密钥策略：遇到 429 限流或 401 失效时自动冷却并切换下一个健康密钥")
							strat := 0
							if s.voiceAiKeyStatus.Strategy == "round_robin" {
								strat = 1
							}
							if settingSegments(c, &strat, "顺序故障切换", "轮询均衡").Label("多密钥策略").Changed() {
								if strat == 1 {
									s.setVoiceAiKeyStrategy("round_robin")
								} else {
									s.setVoiceAiKeyStrategy("failover")
								}
							}
						})
					}
					if len(keys) > 0 {
						q := strings.ToLower(strings.TrimSpace(s.voiceAiKeysQuery))
						shown := make([]VoiceAiKeyEntry, 0, len(keys))
						for _, entry := range keys {
							provName := voiceAiKeyProviderLabel(entry.Provider)
							if q == "" ||
								strings.Contains(strings.ToLower(entry.Label), q) ||
								strings.Contains(strings.ToLower(entry.Masked), q) ||
								strings.Contains(strings.ToLower(provName), q) ||
								strings.Contains(strings.ToLower(entry.Provider), q) {
								shown = append(shown, entry)
							}
						}
						ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							settingSearch(c, &s.voiceAiKeysQuery).Label("搜索 AI 密钥").Placeholder("搜索密钥备注、服务商或摘要").Width(240).MaxWidthPercent(100).Shrink(1)
							ui.Row(c).Gap(space2).AlignItems(ui.Center).Children(func() {
								summary := fmt.Sprintf("共 %d 个", len(keys))
								if q != "" {
									summary = fmt.Sprintf("匹配 %d / %d 个", len(shown), len(keys))
								}
								ui.Text(c, summary).FontSize(textSize(c, fontCaption)).TextColor(colors(c).muted).FontFeatures("tnum")
								if len(keys) > 1 && miniAction(c, "清除全部").Label("清除全部 AI 密钥").Clicked() {
									s.deleteVoiceAiKey("")
								}
							})
						})
						if len(shown) == 0 {
							row(c, "没有匹配的密钥", "换个关键词试试，或清空当前筛选", func() {
								if actionButton(c, "清空搜索").Clicked() {
									s.voiceAiKeysQuery = ""
								}
							})
						} else {
							ui.List(c, len(shown), func(k int) {
								entry := shown[k]
								revealed, isRevealed := s.revealedAiKeys[entry.ID]
								ui.Column(c).FillWidth().Children(func() {
									if k > 0 {
										inlineListDivider(c)
									}
									item := ui.Row(c)
									applyInlineListRowStyle(c, item, space2, subRowMin, false)
									item.Children(func() {
										ui.Column(c).Grow(1).Basis(0).MinWidth(0).Shrink(1).Gap(2).Children(func() {
											ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
												title := entry.Label
												if strings.TrimSpace(title) == "" {
													title = fmt.Sprintf("密钥 #%d", k+1)
												}
												listText(c, title).FontWeight(500).Shrink(1)
												statusPill(c, voiceAiKeyProviderLabel(entry.Provider), pillNeutral)
												if !entry.Enabled {
													statusPill(c, "已停用", pillWarning)
												}
											})
											displayKey := entry.Masked
											if isRevealed && revealed != "" {
												displayKey = revealed
											}
											keyLine := ui.Text(c, displayKey).FontSize(textSize(c, fontCaption)).TextColor(colors(c).muted).SingleLine().MinWidth(0).Shrink(1)
											if isRevealed {
												keyLine.TextColor(colors(c).text).Tooltip(displayKey)
											}
										})
										ui.Row(c).Gap(space2).AlignItems(ui.Center).Shrink(0).Children(func() {
											viewText := "查看"
											if isRevealed {
												viewText = "隐藏"
											}
											if miniAction(c, viewText).Label(viewText + "密钥 " + entry.Label).Clicked() {
												s.revealVoiceAiKey(entry.ID, false)
											}
											if miniAction(c, "复制").Label("复制密钥 " + entry.Label).Clicked() {
												s.revealVoiceAiKey(entry.ID, true)
											}
											enabled := entry.Enabled
											if settingsSwitch(c, &enabled).Label("启用密钥 " + entry.Label).Changed() {
												s.upsertVoiceAiKey(entry.ID, entry.Label, entry.Provider, "", enabled)
											}
											onIntent(c, item, func() {
												if miniAction(c, "删除").Label("删除密钥 " + entry.Label).Clicked() {
													s.deleteVoiceAiKey(entry.ID)
												}
											})
										})
									})
								})
							}).MaxHeight(subRowMin * 5)
						}
					}
				})
			})
			s.settingBlock(c, "voice/AI 模型", func() {
				subContent(c, func() {
					blockHeader(c, "模型", "填写或从当前服务商拉取可用模型，支持实测连通性与延迟", true)
					ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
						if settingInput(c, &s.config.VoiceAiModel).Label("AI 模型名").Placeholder(voiceAiProviderDefaultModel(s.config.VoiceAiProvider)).Grow(1).Basis(200).MinWidth(150).Shrink(1).Changed() {
							s.scheduleSaveConfig()
						}
						if len(s.voiceAiModels) > 0 {
							modelOptions := make([]searchableOption, 0, len(s.voiceAiModels))
							for _, m := range s.voiceAiModels {
								modelOptions = append(modelOptions, searchableOption{Value: m, Label: m})
							}
							display := s.config.VoiceAiModel
							if strings.TrimSpace(display) == "" {
								display = "选择已拉取模型"
							}
							searchableSelect(
								c,
								"已拉取模型",
								display,
								"搜索 AI 模型",
								"搜索模型名称",
								"还没有可用模型",
								&s.voiceAiModelPickerOpen,
								&s.voiceAiModelPickerQuery,
								modelOptions,
								s.config.VoiceAiModel,
								300,
								nil,
								func(chosen string) {
									s.config.VoiceAiModel = chosen
									s.saveConfig()
								},
							).Width(200).MaxWidthPercent(100).Shrink(1)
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
						blockHeader(c, "自定义提示词", "仅处理预设设为「自定义预设」时生效", true)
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
					blockHeader(c, "按应用覆盖 AI 预设", "为不同软件单独选择润色预设、附加场景说明或关闭 AI", true)
					s.appPickerBar(c, &s.voiceAiPickerOpen, &s.voiceAiPickerQuery, &s.newVoiceAiApp, func(app string) bool {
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
						if primaryAction(c, "添加 / 更新").Label("添加应用 AI 规则").Clicked() {
							addAiRule()
						}
					})
					removeIdx := -1
					if len(s.config.VoiceAiAppRules) > 0 {
						q := strings.ToLower(strings.TrimSpace(s.voiceAiAppsQuery))
						shown := make([]int, 0, len(s.config.VoiceAiAppRules))
						for i, rule := range s.config.VoiceAiAppRules {
							presetName := nameOf(voiceAiAppPresetChoices, rule.Preset)
							if q == "" ||
								strings.Contains(strings.ToLower(rule.App), q) ||
								strings.Contains(strings.ToLower(presetName), q) ||
								strings.Contains(strings.ToLower(rule.Instruction), q) {
								shown = append(shown, i)
							}
						}
						inlineListSearchBar(c, "搜索应用 AI 规则", "搜索程序名、预设或场景说明", &s.voiceAiAppsQuery, len(shown), len(s.config.VoiceAiAppRules))
						if len(shown) == 0 {
							row(c, "没有匹配的应用 AI 规则", "换个关键词试试，或清空当前筛选", func() {
								if actionButton(c, "清空搜索").Clicked() {
									s.voiceAiAppsQuery = ""
								}
							})
						} else {
							ui.List(c, len(shown), func(k int) {
								i := shown[k]
								rule := s.config.VoiceAiAppRules[i]
								desc := nameOf(voiceAiAppPresetChoices, rule.Preset)
								if rule.Instruction != "" {
									desc += "；" + rule.Instruction
								}
								ui.Column(c).FillWidth().Children(func() {
									if k > 0 {
										inlineListDivider(c)
									}
									item := ui.Row(c)
									applyInlineListRowStyle(c, item, space2, subRowMin, false)
									item.Children(func() {
										ui.Column(c).Grow(1).Basis(0).MinWidth(0).Shrink(1).Gap(2).Children(func() {
											listText(c, rule.App).FontWeight(500)
											caption(c, desc)
										})
										onIntent(c, item, func() {
											if miniAction(c, "删除").Label("删除应用 AI 规则 " + rule.App).Clicked() {
												removeIdx = i
											}
										})
									})
								})
							}).MaxHeight(subRowMin * 5)
						}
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
