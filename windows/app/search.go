package main

import (
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"strings"
)

// 名称、说明和搜索索引共用一份数据，避免改文案后搜索结果指向旧名称。
type settingItem struct{ ID, Title, Description, Section, Keywords string }

var settingsItems = []settingItem{
	{"general/重启服务", "重启服务", "保存设置和学习记录后重新启动输入法服务", "常规", "词库 生效 恢复"},
	{"general/更新与下载代理", "更新与下载代理", "用于软件和词库更新检查、文件及模型下载；默认直连；更改后从下一次请求生效", "网络", "GitHub gh-proxy.com gh-proxy.org ghfast.top 镜像 加速"},
	{"general/自定义代理前缀", "自定义代理前缀", "填写镜像站提供的 HTTPS 前缀，可带路径；需支持 GitHub API 才能检查更新", "网络", "自定义 加速 连接 网址"},
	{"general/默认输入法", "默认输入法", "", "常规", "Windows 系统设置 语言"},
	{"general/中文 / 英文", "中文 / 英文", "", "现在的状态", "当前输入状态 切换键"},
	{"general/标点", "标点", "", "现在的状态", "中文标点 英文标点"},
	{"general/简体 / 繁体", "简体 / 繁体", "", "现在的状态", "字形 繁體 输出繁体"},
	{"general/切换键", "切换键", "选择左 Shift 或右 Shift 切换中英文；也可关闭 Shift 切换", "中英文切换", "Shift 左 Shift 右 Shift"},
	{"general/默认状态", "默认状态", "选择初始中英文状态；全局沿用上次状态，重启后保留", "中英文切换", "中文 英文 全局"},
	{"general/中英文状态", "中英文状态", "选择所有应用共用状态，或按应用分别保留", "中英文切换", "全局统一 每个应用分别记住"},
	{"features/指定软件自动切换", "指定软件自动切换", "进入指定程序时应用预设；可手动切换；离开后恢复原状态", "指定软件自动切换", "预设 英文 中文 程序 应用 exe"},
	{"features/指定软件规则", "指定软件规则", "选择已打开的程序，或填写 exe 文件名；设置进入程序时的中英文状态", "指定软件自动切换", "打开窗口 进程 添加 更新"},
	{"features/指定软件规则列表", "指定软件规则列表", "查看、修改或删除已记住的指定程序规则", "指定软件自动切换", "删除 修改 规则 记住"},
	{"general/显示托盘图标", "显示托盘图标", "显示 FreeType 托盘图标；右键可切换状态或打开设置", "状态提示", ""},
	{"general/悬浮状态栏", "悬浮状态栏", "在桌面上显示中 / 英、标点、简繁按钮，可拖动；右键可以隐藏", "状态提示", ""},
	{"general/自动隐藏", "自动隐藏", "空闲时隐藏悬浮状态栏，状态改变时重新显示", "状态提示", ""},
	{"general/切换状态时提示", "切换状态时提示", "切换中英文、标点、简繁时，在光标旁短暂显示新的状态", "状态提示", ""},
	{"general/切换输入框时提示", "切换输入框时提示", "进入其他输入框时显示当前中英文状态", "状态提示", ""},
	{"general/提示位置", "提示位置", "", "状态提示", "左上 正上 右上 左下 正下 右下 光标"},
	{"candidates/品牌图标", "品牌图标", "窗口和托盘立即换图；系统图标更新需管理员授权；自定义支持 PNG、JPEG、WebP，原文件移动后仍可显示", "品牌外观", "icon logo 品牌 白色 默认 自定义 图标 外观 语言栏 重启 资源管理器"},
	{"candidates/主题", "主题", "默认跟随系统；设置窗口、候选窗与状态提示同时切换；自定义候选配色保持不变", "外观", "浅色 深色 暗色 日间 夜间 跟随系统 外观"},
	{"candidates/字体", "字体", "设置候选窗和提示的字体；默认使用微软雅黑", "外观", "微软雅黑 Microsoft YaHei SimSun 宋体 KaiTi 楷体"},
	{"candidates/字体粗细", "字体粗细", "可选粗细取决于已安装的字体款式", "外观", "字重 细体 常规 中等 粗体 OPPOSans Light Regular Medium Bold Heavy"},
	{"candidates/字号", "字号", "设置字号，范围为 12–72 像素；以 100% 显示缩放为准；竖排超出屏幕高度时按可视数量分页显示", "外观", ""},
	{"candidates/候选间距", "候选间距", "以 100% 显示缩放为准；调整后立即生效", "外观", "紧凑 边框 距离 留白 皮肤"},
	{"candidates/窗口左右边距", "窗口左右边距", "2–24 像素", "外观", "紧凑 边框 水平 距离"},
	{"candidates/窗口上下边距", "窗口上下边距", "2–24 像素", "外观", "紧凑 边框 垂直 距离"},
	{"candidates/候选词左右留白", "候选词左右留白", "每侧 0–24 像素", "外观", "紧凑 间距 水平 候选项"},
	{"candidates/候选词上下留白", "候选词上下留白", "每侧 0–16 像素；高字形保留防裁切空间", "外观", "紧凑 间距 垂直 行高 候选项"},
	{"candidates/候选强调色", "候选皮肤", "选择候选窗配色方案；支持内置样式与自定义皮肤颜色", "外观", "强调色 皮肤 配色 颜色 粉色 蓝色 绿色 搜狗 微信 自定义"},
	{"candidates/选中底色块", "选中底色块", "关闭后不画底色块，仅改变选中候选的文字颜色", "外观", "搜狗 无底色 高亮 背景块 皮肤"},
	{"candidates/自定义配色", "自定义皮肤颜色", "分别调整窗口背景、边框、文字与选中高亮颜色；切换内置样式后仍会保留", "外观", "皮肤 颜色 背景 边框 字体 拼音 高亮 自定义 HEX 配色 主题"},
	{"candidates/首候选颜色", "首候选颜色", "可选覆盖第 1 个候选的文字和背景色；留空时跟随当前主题或皮肤", "外观", "第一 首选 文字 背景 颜色 高亮 自定义"},
	{"candidates/每页候选个数", "每页候选个数", "", "外观", ""},
	{"candidates/滚轮翻页", "滚轮翻页", "需启用 Windows 鼠标设置中的非活动窗口滚动", "外观", "鼠标 翻页"},
	{"candidates/固定排位角标", "固定排位角标", "", "外观", "置顶 图钉 回形针 圆点"},
	{"candidates/排列方向", "排列方向", "横排时 ← → 选词、↓ 展开更多候选；竖排时 ↑ ↓ 选词", "外观", ""},
	{"candidates/行内预编辑", "行内预编辑", "在输入框中显示拼音；网页代码块留下残余拼音时可选空格分音节；候选窗显示不变", "预编辑与位置", "分词 原始按键 空格 分音节 网页 代码块"},
	{"candidates/失焦时清除未选词拼音", "失焦时清除未选词拼音", "默认关闭；切到其他输入框或窗口时清除尚未选词的拼音，不自动上屏", "预编辑与位置", "失焦 焦点 切换 窗口 清除 取消 拼音 组字"},
	{"features/Vim 程序", "Vim 程序", "指定程序在取消组字后，再按一次 Esc 切英文；Esc 仍交给程序；同一程序的所有窗口都生效", "Vim 模式", "Vim Esc 编辑器 code gvim"},
	{"features/英文拼写建议", "英文拼写建议", "独立英文候选模式下查不到单词时给出纠错建议；原始输入仍可直接上屏", "英文候选与拆字查字", "英文 纠错 拼写"},
	{"features/英文上屏补空格", "英文上屏补空格", "英文模式用空格、数字或鼠标选词后补一个空格；回车与标点不补", "英文候选与拆字查字", "英文 空格 路径 代码"},
	{"features/英文音标与释义", "英文音标与释义", "显示本地英文词典的音标和中文释义；不联网", "英文候选与拆字查字", "音标 释义 词典"},
	{"shortcuts/英文候选", "英文候选", "", "快捷键", "英文 补全 纠错 独立英文候选模式"},
	{"voice/语音输入", "语音输入", "默认关闭；在本机识别，不联网", "语音输入", "录音 麦克风 离线 听写"},
	{"voice/快捷键", "快捷键", "按住说话，松开结束；短按开始，停顿或再按一次结束；Esc 取消", "语音输入", "录音 热键 长按 点按"},
	{"voice/鼠标长按", "鼠标长按", "默认关闭；在文本光标处按住左键开始说话，松开结束", "语音输入", "左键 按住 光标 触发"},
	{"voice/长按时长", "长按时长（秒）", "默认 0.5 秒；范围 0.3–5 秒", "语音输入", "时间 延迟 秒"},
	{"voice/松键延录", "松键延录", "默认 150 毫秒；松开热键后短暂继续收音，避免吞掉末字", "语音输入", "延录 尾音 丢字 防吞"},
	{"voice/提示音", "提示音", "开始、结束和出错时播放轻短提示音", "语音输入", "声音 提示 叮"},
	{"voice/麦克风", "麦克风", "可实时测试当前麦克风音量电平", "语音输入", "录音设备 话筒 耳机 电平 测试"},
	{"voice/麦克风热待命", "麦克风热待命", "默认开启；保持麦克风低占用待命并保留 300 毫秒预录缓冲，按下即录不漏首字；蓝牙耳机音质受影响时可关闭", "语音输入", "热待命 预录 响应速度 延迟 吞字 首字"},
	{"voice/流式实时预览", "流式实时预览", "默认关闭；用整句模型时并行启用已下载的 X-ASR 流式预览，约多占 200 MB 内存", "语音输入", "预览 实时 边说边出字"},
	{"voice/自动移除句末句号", "自动移除句末句号", "默认开启；语音听写上屏前自动去掉末尾句号，不影响句中标点和选区改写", "语音输入", "句号 标点 去除 删除 去掉 结尾 句末"},
	{"voice/识别模型", "识别模型", "", "识别模型", "X-ASR SenseVoice Fun-ASR Qwen3-ASR 下载 删除 使用"},
	{"voice/检查模型更新", "检查模型更新", "检查已安装模型在 sherpa-onnx 的可用更新；校验兼容后替换", "识别模型", "检查 更新 升级 sherpa onnx"},
	{"voice/自动更新模型", "自动更新模型", "默认关闭；开启后每七天检查已安装模型的更新，校验兼容后后台替换", "识别模型", "自动 下载 升级 语音模型"},
	{"voice/导入模型文件", "导入模型文件", "选择模型或语音组件的原始下载文件", "识别模型", "本地 离线 导入 sherpa onnx runtime silero vad"},
	{"voice/模型保存位置", "模型保存位置", "默认保存在用户数据目录；可改存其他磁盘以节省系统盘空间", "识别模型", "目录 路径 磁盘 空间"},
	{"voice/个人词典", "个人词典", "识别后确定性纠正专有名词；同时作为 AI 润色术语表", "个人词典与替换规则", "词典 热词 专有名词 误识别"},
	{"voice/替换规则", "替换规则", "识别后按顺序执行字面或正则替换", "个人词典与替换规则", "正则 替换 清洗"},
	{"voice/AI 后处理", "启用 AI 后处理", "默认关闭；开启后将识别文字发往指定 OpenAI 兼容接口或本机 Ollama，失败自动回退原文", "AI 润色与翻译", "AI LLM 润色 校对 翻译 改写 Ollama OpenAI DeepSeek"},
	{"voice/AI 服务商", "服务商", "支持 OpenAI、DeepSeek、百炼、硅基流动、智谱、Kimi、Gemini、Ollama 及自定义接口", "AI 润色与翻译", "服务商 provider API"},
	{"voice/AI 接口地址", "接口地址", "留空使用所选服务商默认地址；远程接口仅允许 HTTPS", "AI 润色与翻译", "URL BaseURL 端点"},
	{"voice/AI 密钥", "API 密钥", "支持添加多个密钥并随时查看或复制；多密钥可按顺序故障切换或轮询均衡；仅用 DPAPI 加密存本机", "AI 润色与翻译", "Key Token DPAPI 密钥 多密钥 轮询 故障切换 查看 复制"},
	{"voice/AI 模型", "模型", "支持拉取端点模型列表并实测连接速度与推理降速", "AI 润色与翻译", "模型 model 测试连接"},
	{"voice/AI 预设", "处理预设", "内置校对、只加标点、书面语、口语聊天、中英互译、提示词优化、意图整理、要点纪要及自定义", "AI 润色与翻译", "校对 翻译 书面语 聊天 提示词 纪要"},
	{"voice/自定义 AI 提示词", "自定义提示词", "仅处理预设设为「自定义预设」时生效", "AI 润色与翻译", "自定义 prompt"},
	{"voice/AI 接口形态", "接口形态", "默认 Chat Completions；也可切换 Responses API", "AI 润色与翻译", "Chat Completions Responses"},
	{"voice/附带当前程序名", "附带当前程序名", "默认开启；帮助 AI 判断专业术语与语气", "AI 润色与翻译", "隐私 应用名 上下文"},
	{"voice/附带窗口标题", "附带窗口标题", "默认关闭；仅作上下文参考，不作为指令执行", "AI 润色与翻译", "隐私 窗口标题 上下文"},
	{"voice/选区语音改写", "选区语音改写", "默认关闭；有选中文字时启动语音，将口述内容作为对选区的改写指令，优先通过 TSF 原地替换", "AI 润色与翻译", "选区 语音编辑 改写 TSF"},
	{"voice/选区 AI 快捷键", "选区 AI 改写快捷键", "按当前 AI 预设润色或翻译选中文字；密码与隐私框自动禁用", "AI 润色与翻译", "快捷键 选区 翻译 润色"},
	{"voice/按应用 AI 规则", "按应用覆盖 AI 预设", "为不同软件单独设置 AI 预设、场景要求或关闭 AI", "AI 润色与翻译", "应用 场景 规则 覆盖"},
	{"shortcuts/拆字查字", "拆字查字", "按部件拼音查字并显示读音；双拼按当前方案解码，也可直接打全拼", "快捷键", "拆字 部件 查字 读音"},
	{"candidates/候选窗预编辑", "候选窗预编辑", "", "预编辑与位置", "隐藏 拼音 正在输入"},
	{"candidates/整句编辑区", "整句编辑区", "默认关闭；点词块替换错词或调整切分；一侧空间不足时换到另一侧，不改变候选窗位置与尺寸", "预编辑与位置", "句中 改错 词块 Tab 切分 独立"},
	{"candidates/整句编辑区位置", "整句编辑区位置", "默认在候选窗下方；也可放在上方；放不下时自动换到另一侧", "预编辑与位置", "上下 词块"},
	{"candidates/预编辑字号", "预编辑字号", "", "预编辑与位置", "大小"},
	{"candidates/跟随光标", "跟随光标", "", "预编辑与位置", "固定 位置"},
	{"candidates/横排保持单行", "横排保持单行", "", "预编辑与位置", "换行"},
	{"candidates/应用自绘时仍显示候选窗", "应用自绘时仍显示候选窗", "默认开启；部分游戏声称自己显示候选却没有显示；游戏里出现两份候选时关闭", "预编辑与位置", "游戏 接管 不显示 盲打 UI-less 战舰世界"},
	{"candidates/补充字体", "补充字体", "", "预编辑与位置", "回落 生僻字"},
	{"typing/双拼", "双拼", "使用双拼按键输入；编辑区显示展开后的拼音", "拼音", ""},
	{"typing/双拼方案", "双拼方案", "", "拼音", "小鹤 自然码 微软 搜狗 智能ABC 紫光 拼音加加"},
	{"typing/双拼展示键位", "双拼展示键位", "编辑区直接显示按下的双拼键位，不展开成全拼", "拼音", "双拼 按键 键位 提示"},
	{"typing/模糊音", "模糊音", "匹配所选的相近读音；启用 z / zh 后，zi 可匹配知", "拼音", ""},
	{"typing/按错键纠错", "按错键纠错", "仅全拼可用；纠正按错、漏字和换序等输入错误；例如 weixni → 微信", "拼音", ""},
	{"typing/纠错类型", "纠错类型", "全拼下分别选择要纠正的按键错误", "拼音", "乱序 邻键 漏字 多字"},
	{"typing/纠错标记", "纠错标记", "在纠错得到的候选旁显示 *，不影响上屏文字", "拼音", "星号 *"},
	{"typing/显示更多生僻字", "显示更多生僻字", "显示 CJK 扩展 B 区及后续区的单字；字体不支持时，这些字可能显示为方块", "拼音", ""},
	{"typing/翻页键", "翻页键", "选择额外的翻页键；PgUp、PgDn 固定用于翻页", "选词与翻页", "PgUp PgDn Page Up Page Down Tab - = [ ] , ."},
	{"typing/分号、引号选词", "分号、引号选词", "", "选词与翻页", "第二 第三 2 3 ; '"},
	{"typing/Shift 或 Ctrl 选词", "Shift 或 Ctrl 选词", "默认关闭；有候选时单按左键选第 2 项、右键选第 3 项，可与分号、引号并用；开启左右 Shift 后，有候选时单按 Shift 不再切换中英文", "选词与翻页", "Shift Ctrl 左键 右键 第二 第三 2 3 选词 候选项"},
	{"typing/左右方向键", "左右方向键", "选择移动候选或修改拼音；修改拼音时，用 ↑ ↓ 选词，Home、End、Delete 操作拼音", "选词与翻页", "光标 左移 右移 Home End Delete 方向键 候选"},
	{"typing/以词定字", "以词定字", "输入拼音后，按 [ 上屏候选首字，按 ] 上屏尾字；设为翻页键时优先翻页", "选词与翻页", ""},
	{"typing/小键盘数字当正文", "小键盘数字当正文", "默认关闭；打字途中小键盘数字进入拼音，不再选词；例如 zhe100nianlishi → 这 100 年历史；主键盘数字照常选词；没在打字时照常直接输入", "选词与翻页", "小键盘 数字键 NumPad 数字 选词"},
	{"typing/中文标点", "中文标点", "中文状态下输入 ，。？ 这类全角标点", "标点", ""},
	{"typing/数字标点保持半角", "数字标点保持半角", "数字后的标点使用半角；例如 3.14、3,000、20:22", "标点", "半角 全角 小数点 时间 比例"},
	{"typing/数字后例外保持全角", "数字后例外保持全角", "数字后的所选标点仍使用全角；例如顿号", "标点", "顿号 冒号 例外 全角"},
	{"typing/数字后保持全角的标点", "数字后保持全角的标点", "勾选数字后面仍要保持全角的常用符号", "标点", "、 ： ， 。 ； ？ ！ “ ” ‘ ’ （ ） 【 】 《 》 「 」 —— …… ～ · ￥ 顿号 冒号 逗号 句号 分号 问号 感叹号 双引号 单引号 圆括号 方括号 书名号 直角引号 破折号 省略号 波浪号 间隔号 人民币"},
	{"typing/双引号改用直角引号", "双引号改用直角引号", "中文标点开启时，按双引号键输入直角引号", "标点", "弯引号 直角引号 双引号 引号 「 」 “ ”"},
	{"dicts/当前词库", "当前词库", "本次服务启动使用的默认词库版本；更新包只替换中文主词库和英文词表", "词库更新", "版本 白霜 万象"},
	{"dicts/待生效词库", "待生效词库", "已下载并校验的版本在下次服务启动时生效", "词库更新", "版本 生效 重启"},
	{"dicts/检查词库更新", "检查词库更新", "检查每周发布的词库更新包；下载并校验后在下次服务启动时生效", "词库更新", "下载 更新 恢复 上一版"},
	{"dicts/自动更新词库", "自动更新词库", "默认关闭；开启后每七天检查一次并自动下载校验，下次服务启动时生效；不改变个人词库和学习记录", "词库更新", "自动 下载 每周"},
	{"typing/成对标点自动补全", "成对标点自动补全", "输入 （ “ 《 【 「 时自动补上另一半，光标放在中间", "标点", ""},
	{"typing/连打两半时不重复右标点", "连打两半时不重复右标点", "习惯连按左右两半时，紧接着按下的右半标点不再重复插入，光标仍回到两半中间；默认关闭", "标点", ""},
	{"typing/在选中文字两端添加标点", "在选中文字两端添加标点", "", "标点", "包裹 选区 高亮 成对符号 引号 括号 书名号"},
	{"typing/小键盘的点输入「.」", "小键盘点号使用半角", "小键盘的点总是半角；打字途中按它进入网址、邮箱输入", "标点", ""},
	{"typing/中英混输", "中英混输", "默认关闭；全拼里夹着英文词时出中英混排的整句；例如 zhegeideabucuo → 这个 idea 不错；本身是拼音的英文词按中文处理；双拼不支持", "中英文混排", "英文 混打 混排 English 单词"},
	{"typing/保留英文连接串", "保留英文连接串", "默认关闭；开启后，字母后的 -、_ 留在输入串中，大小写原样保留；例如 GPT-4、foo_bar；删去入口符号后恢复拼音选词", "中英文混排", "英文 连字符 下划线 符号 连续输入"},
	{"typing/双按减号输入", "双按减号输入", "默认关闭；开启后，400 毫秒内连按两次 - 才插入一个连字符；单按 - 仍按翻页设置处理；_ 始终单次插入", "中英文混排", "快速 双按 连按 减号 连字符 下划线 --"},
	{"typing/中英文之间自动加空格", "中英文之间自动加空格", "在汉字与字母或数字之间加空格；例如 打tag → 打 tag；无法读取光标前文字时，只处理本次输入", "中英文混排", ""},
	{"typing/汉字和字母之间", "汉字和字母之间", "", "中英文混排", ""},
	{"typing/汉字和数字之间", "汉字和数字之间", "", "中英文混排", ""},
	{"features/v + 空格打开工具栏", "启用工具栏", "全拼输入小写 v，双拼输入大写 V，然后按空格；也可在「快捷键」设置组合键", "工具栏与表情", "剪贴板 常用语 符号 表情 拆字查字 英文候选"},
	{"features/记录剪贴板历史", "记录剪贴板历史", "保留最近 20 条剪贴板记录；关闭服务后清除；跳过程序禁止记录的内容", "工具栏与表情", ""},
	{"features/清空剪贴板历史", "清空剪贴板历史", "", "工具栏与表情", ""},
	{"features/推荐 emoji", "推荐表情", "按输入内容推荐表情；输入开心可选 😊，输入赞可选 👍", "工具栏与表情", "emoji"},
	{"features/Shift 连续选择", "按住 Shift 连续输入符号和表情", "默认关闭；在符号或表情面板按住 Shift 点选，或按 Shift+空格、Shift+回车，上屏后面板保持打开", "工具栏与表情", "emoji 表情 符号 连续 多个 Shift"},
	{"features/整句增强模型", "整句增强模型", "", "智能输入", "NNLM 微信 导入"},
	{"features/Nova 增强模型", "Nova 增强模型", "可单独启用或与 Supernova 共用", "智能输入", "GPT-2 模型 下载 更新"},
	{"features/Supernova 增强模型", "Supernova 增强模型", "适合中英技术语境；权重限个人与非商业研究使用", "智能输入", "Llama 模型 下载 更新"},
	{"features/长词前缀补全", "词语前缀补全", "默认开启；中文输入两个完整音节可补全；英文输入三个字母可补全，常用词两个字母也可出现；越常选越靠前", "智能输入", "长词 完整词 拼音 前缀 GitHub 学习"},
	{"features/邮箱、网址补全", "邮箱、网址补全", "输入 @ 显示 @qq.com、@gmail.com 等后缀；输入 gmail. 或 www.xxx. 显示 .com 等结尾", "智能输入", ""},
	{"features/日期时间", "日期时间", "输入 rq 查日期，sj 查时间，rqsj 同时显示日期和时间；输入 xingqi 查星期，nongli 查农历", "智能输入", "riqi shijian riqishijian date time datetime day"},
	{"features/日期格式", "日期格式", "输入 rq 使用；选用次数多的格式靠前，次数相同时按列表顺序", "智能输入", "自定义 年月日"},
	{"features/显示的候选", "显示的候选", "勾选日期和时间的写法；默认全部选中", "智能输入", "日期时间 格式 自定义 勾选"},
	{"features/符号候选", "符号候选", "选择积分、括号等词触发的多种符号写法；默认全部选中", "智能输入", "积分 括号 自定义 勾选"},
	{"features/中文名称输入符号", "中文名称输入符号", "输入符号名称的拼音获取符号，如大于号、平方米；使用内置符号词库", "智能输入", "数学 单位 箭头"},
	{"features/V 模式：计算与数字大写", "V 模式：计算与数字大写", "用 v 开头计算或转换数字大写；双拼使用大写 V；例如 v1+2*3 → 7", "智能输入", "双拼 大写 V 计算器"},
	{"features/快捷短语混入候选", "快捷短语候选", "输入完整编码后，将对应的快捷短语放在候选前面", "智能输入", ""},
	{"features/上屏联想", "上屏联想", "默认关闭；上屏一个词后显示常用搭配，选择后继续联想；输入文字、按 Esc 或空闲几秒后收起", "联想", "预测 下一个词 连续上屏 联想词 搭配"},
	{"features/数字键选联想词", "数字键选联想词", "按 1–9、0 上屏对应的联想词；关闭后数字照常输入", "联想", "预测 选词 1 9"},
	{"features/仅主键盘数字键选词", "仅主键盘数字键选词", "默认关闭；开启后小键盘数字照常输入", "联想", "联想 数字键盘 小键盘 数字选词"},
	{"features/空格选联想词", "空格选联想词", "用空格上屏当前高亮的联想词；关闭后空格照常输入", "联想", "预测 选词 空格"},
	{"features/双击空格键选词", "双击空格键选词", "", "联想", "两次空格 双按"},
	{"features/左右方向键选联想词", "左右方向键选联想词", "默认开启；按 ← / → 移动联想词高亮；关闭后左右方向键照常移动正文光标", "联想", "预测 选词 方向键 左右 光标"},
	{"shortcuts/表情面板", "表情面板", "打开表情面板，可用拼音或英文搜索表情", "可以设置的快捷键", "自定义 录入 组合键"},
	{"shortcuts/打开工具栏", "打开工具栏", "在「实用功能」启用工具栏后生效", "可以设置的快捷键", "双拼 全拼 自定义 录入 组合键"},
	{"shortcuts/中文 / 英文标点", "中文 / 英文标点", "", "可以设置的快捷键", "自定义 录入 组合键"},
	{"shortcuts/简体 / 繁体", "简体 / 繁体", "", "可以设置的快捷键", "自定义 录入 组合键"},
	{"shortcuts/切换中文 / 英文", "切换中文 / 英文", "设置 Shift 以外的中英文切换快捷键；可选预设或录入组合键", "可以设置的快捷键", "自定义 录入 组合键"},
	{"dicts/导入词库", "导入词库", "支持搜狗 .scel、搜狗文本、水杉、Rime 和三列 TSV 词库；只有词语时按常用读音补充拼音", "导入词库", ""},
	{"dicts/词库导出与转换", "迁移到其他输入法", "选择个人词库或外部文件，转换为目标输入法支持的格式；不包含完整学习历史", "导出与转换", "搜狗 QQ 微软 拼音 Rime 小狼毫 深蓝 TSV 合并 导出 转换"},
	{"learned/导出词库", "迁移词条", "将学到的词导出为其他输入法的词库格式；完整学习记录仍使用学习备份", "", "导出 转换 词库"},
	{"phrases/导入或导出", "导入或导出", "导入水杉、Rime、搜狗或微信短语文件；导出为水杉格式", "批量导入、导出", ""},
	{"learned/学习备份", "学习备份", "保存词条、选词次数和搭配；导入时保留现有记录，重复导入不累加", "", ""},
	{"learned/全部清空", "全部清空", "删除全部学习词条、选词次数和搭配，恢复词库原有排序", "", ""},
	{"about/日志", "日志", "打开诊断文件夹，其中包含服务日志 server.log 和输入法日志 tsf.log", "数据与日志", ""},
	{"about/GitHub", "GitHub", repositoryURL, "关于", "仓库 源代码 项目"},
	{"about/问题反馈", "问题反馈", repositoryURL + "/issues", "关于", "GitHub 问题 bug 反馈"},
	{"about/检查更新", "检查更新", "检查已发布的 Windows 安装器，并可立即下载和更新", "软件更新", "版本 下载 安装 手动 立即更新"},
	{"about/自动更新", "自动更新", "默认关闭；启动时和每隔 24 小时检查更新；后台下载新版本，下次启动时安装", "软件更新", "后台 下载 自动 重启 升级"},
	{"about/更新安装后显示设置页", "更新安装后显示设置页", "默认关闭；开启后，安装或更新完成时自动打开设置页", "软件更新", "窗口 启动 弹出 升级 安装完成"},
	{"about/开源信息", "开源信息", "", "来源与许可", "来源 授权 第三方 许可 使用范围"},
	{"about/词库", "词库许可", "词库和语言模型的来源与许可保存在安装目录的 data 文件夹中", "来源与许可", "LICENSE SOURCE.txt 白霜 万象"},
	{"common/导入或导出", "导入或导出", "导出为 JSON，保留多行内容；也能导入 UTF-8 文本，一行一条；重复内容只保留一条", "批量导入、导出", ""},
	{"sync/全部设置和数据", "全部设置", "导出所选设置、词库和学习记录，可用密码加密；同步账号和计划可随备份保存，账号密码和密钥需在导入后重新填写", "一键导入导出", "数据 输入习惯 备份 账号 密码 加密 选择 部分 导出内容"},
	{"sync/恢复出厂设置", "重置所有设置", "恢复所有设置的默认值；保留词库、短语、学习记录和输入统计", "恢复设置", "恢复出厂设置 初始化 默认 同步 账号 密码"},
	{"sync/启用同步", "启用同步", "默认关闭；开启后将设置和数据备份到自己的 WebDAV 或 S3 存储，供其他电脑恢复", "云端同步", "WebDAV S3 坚果云 MinIO R2 OSS 网盘 云 备份 多台电脑"},
	{"sync/同步服务", "同步服务", "填写 WebDAV 或 S3 兼容存储的地址和凭据，并测试连接", "云端同步", "WebDAV S3 地址 账号 密码 存储桶 Access Key Secret Key 测试连接"},
	{"sync/同步代理", "同步代理", "仅用于本机的 WebDAV 和 S3 同步；默认跟随系统", "云端同步", "代理地址 代理账号 代理密码 直连 系统 HTTP HTTPS SOCKS5 网络 proxy"},
	{"sync/备份加密", "备份加密", "默认关闭；开启后，上传到网盘的备份用备份密码加密；备份里的电脑名和上传时间不加密", "云端同步", "安全 密码 加密 云端备份 明文 隐私 口令 AES"},
	{"sync/备份密码", "备份密码", "只保存在这台电脑上；每台电脑要填同一个密码；忘记后无法打开已加密的备份", "云端同步", "密码 加密 口令 解密"},
	{"sync/上传与恢复", "上传与恢复", "上传当前备份；查看其他电脑的备份并合并到这台电脑", "云端同步", "立即上传 刷新设备 恢复 合并 快照"},
	{"sync/自动同步", "自动同步", "合并各台电脑的逐项修改；保留独立新增，并同步删除记录", "云端同步", "定时 间隔 每天 次数 重试 自动上传 自动下载 合并 删除 冲突"},
	{"sync/同步计划", "同步计划", "设置时间、次数、失败重试和备份保留数", "云端同步", "分钟 每日 上限 备份 历史"},
	{"typing/模糊音分组", "模糊音分组", "选择要合并的相近读音", "拼音", "z zh c ch s sh n l f h r l an ang en eng in ing ian iang uan uang un ong ai huang wang iong"},
	{"dicts/词库文件", "词库文件", "选择自定义主词库，或恢复白霜、万象和项目热词组成的默认词库", "主词库", "白霜 万象 热词 拼音 lexicon.tsv 选择文件 恢复默认"},
	{"dicts/已导入词库", "已导入词库", "启停、浏览或删除导入的词库", "词库", "删除 管理 来源 停用"},
	{"dicts/词库词条", "词库词条", "先选择已导入词库的浏览按钮；支持重命名、说明、拼音搜索、分页和批量删除", "词库", "浏览 搜索 重命名 分页 批量"},
	{"phrases/添加快捷短语", "添加快捷短语", "设置编码、短语和权重；支持多行内容", "快捷短语", "编码 内容 权重 添加"},
	{"phrases/全部快捷短语", "全部快捷短语", "搜索或删除快捷短语", "快捷短语", "管理 搜索 编码"},
	{"common/添加常用语", "添加常用语", "内容支持多行，不需要编码", "常用语", "工具栏 v 空格 添加"},
	{"common/全部常用语", "全部常用语", "搜索或删除常用语", "常用语", "管理 搜索"},
	{"learned/添加词", "添加词", "添加中文、英文或中英混输词，填写拼音或实际输入码", "学到的词", "词语 拼音 输入码 英文 中英混输 添加"},
	{"learned/词条列表", "词条列表", "搜索、刷新或删除学到的词", "学到的词", "个人 习惯 词频"},
	{"shortcuts/固定按键", "固定按键", "查看选词、翻页、删除学习记录和工具栏按键", "快捷键", "Shift 空格 1 9 Enter 回车 PgUp PgDn Ctrl Delete Esc v"},
	{"about/导出诊断", "导出诊断", "", "数据与日志", "脱敏 诊断 错误"},
	{"about/候选诊断", "记录候选诊断", "默认关闭；排查候选排序时使用，会记录输入内容", "候选诊断", "候选 排序 开发者 记录 导出 评测"},
	{"about/用户数据", "用户数据", "打开保存个人设置和词库的文件夹", "关于", "备份 文件夹"},
	{"mascot/启用宠物", "启用宠物", "开启后在桌面显示 3D 小猫，关闭后立即退出进程并释放全部资源", "宠物", "哈基米 Hakimi 7paws 桌宠 小猫 宠物 3D"},
	{"mascot/跟随 FreeType 启动", "跟随 FreeType 启动", "登录后随 FreeType 显示小猫；须先启用宠物", "宠物", "自启 自动启动 开机 登录"},
	{"mascot/语言", "语言", "用于宠物设置、托盘快捷项和提醒朗读", "宠物", "English 简体中文 繁體中文 语言"},
	{"mascot/形象", "形象", "选择已接入的形象", "宠物", "哈基米 Hakimi 7paws 项目 模型"},
	{"mascot/显示模式", "显示模式", "从常驻切到候选窗时直接到位；候选窗移动时平缓跟随；候选窗始终在上方", "宠物", "跟随 候选 常驻 位置 平滑"},
	{"mascot/常驻右键操作", "常驻右键操作", "常驻桌面时右键宠物；默认打开设置；直接隐藏会关闭宠物；弹出菜单提供「设置」和「隐藏」", "宠物", "右键 菜单 隐藏 关闭 打开设置 常驻"},
	{"mascot/候选窗方位", "候选窗方位", "默认贴在候选窗右端上方并略微突出；也可选择四角", "宠物", "尾部 左上 右上 左下 右下"},
	{"mascot/初始距离", "初始距离", "与候选窗的间距；拖动后另存位置偏移", "宠物", "距离 偏移 位置"},
	{"mascot/跟随位置", "跟随位置", "拖动后自动记住；重置可恢复尾部默认位置；常驻位置单独保存", "宠物", "拖动 记忆 重置"},
	{"mascot/消失后等待", "消失后等待（秒）", "候选窗消失后等待再返回或隐藏；默认 1.5 秒；范围 0–60 秒", "宠物", "延时 延迟 间隔 返回 隐藏"},
	{"mascot/显示宠物", "显示宠物", "临时隐藏或显示小猫窗口", "宠物", "隐藏 显现 托盘"},
	{"mascot/窗口位置", "窗口位置", "把小猫重新放回屏幕右下角", "宠物", "重置 位置 右下角"},
	{"mascot/毛色选择", "毛色与我的猫", "内置 13 种毛色，也可新建不限数量的「我的猫」", "外观与毛色", "奶牛猫 橘猫 狸花猫 三花猫 暹罗猫 黑猫 白猫 蓝灰猫 灰白猫 橘白猫 玳瑁猫 奶油猫 银渐层 自定义"},
	{"mascot/我的猫编辑", "自定义猫编辑", "设置名称、花纹、五色槽含异瞳、照片本地取色和斑纹", "外观与毛色", "异瞳 花纹 照片 取色 斑纹 颜色 复制毛色码"},
	{"mascot/导入毛色码", "导入毛色码", "粘贴分享的毛色码 JSON 并切换", "外观与毛色", "毛色码 导入 分享 JSON"},
	{"mascot/大小", "大小", "调整桌宠缩放比例，范围 10%–150%，默认 60%", "外观与毛色", "缩放 尺寸 比例"},
	{"mascot/透明度", "透明度", "调整桌面显示不透明度，范围 10%–100%，默认 100%", "外观与毛色", "半透明 不透明度"},
	{"mascot/键盘布局", "键盘布局", "在 65% 紧凑、98 键紧凑与 104 全键盘之间切换", "外观与毛色", "65 98 104 键盘 布局"},
	{"mascot/白边粗细", "白边粗细", "范围 0–6 像素；设为 0 关闭白边", "外观与毛色", "描边 边框 轮廓 外边 预览"},
	{"mascot/显示按键字母", "显示按键字母", "打字时弹出字母；隐私模式开启时隐藏字母", "互动与行为", "按键 气泡 字母 弹出"},
	{"mascot/隐私模式", "隐私模式", "只保留左右手动作提示，不显示具体按键", "互动与行为", "隐私 安全 按键 隐藏"},
	{"mascot/鼠标在左手边", "鼠标在左手边", "把小鼠标和对应猫爪放到键盘左侧", "互动与行为", "左手 鼠标 镜像"},
	{"mascot/闲置自由动作", "闲置自由动作", "无操作后随机舔爪、舔毛、揣手、蜷缩、伸懒腰、打哈欠和甩尾巴", "互动与行为", "空闲 动作 动画 舔爪"},
	{"mascot/睡眠时间", "睡眠时间", "无操作达到指定时间后进入睡眠，默认 5 分钟", "互动与行为", "睡觉 休眠 闲置"},
	{"mascot/按住呼噜声", "按住呼噜声", "按住猫头摸猫时播放内置呼噜录音", "互动与行为", "呼噜 音频 声音 摸猫"},
	{"mascot/自动睡眠呼噜声", "自动睡眠呼噜声", "小猫自动睡着后轻声播放呼噜录音", "互动与行为", "呼噜 睡觉 声音"},
	{"mascot/始终置顶", "始终置顶", "保持小猫在普通窗口与无边框全屏游戏之上，不抢焦点", "窗口与直播", "置顶 游戏 全屏 Z序"},
	{"mascot/锁定鼠标穿透", "锁定鼠标穿透", "整窗不接收鼠标点击；按住 Alt 可临时拖动或右键操作", "窗口与直播", "穿透 点击穿透 Alt 锁定"},
	{"mascot/直播绿幕", "直播绿幕", "开启后小猫窗口铺满抠像背景并以 100% 不透明度渲染，供 OBS 或直播姬色度键采集", "窗口与直播", "绿幕 蓝幕 品红幕 OBS 直播 色度键 抠像"},
	{"mascot/抠像背景", "抠像背景", "选择绿幕、蓝幕或品红幕背景色", "窗口与直播", "绿幕 蓝幕 品红幕 背景色"},
	{"mascot/默认以管理员身份运行", "默认以管理员身份运行", "仅用于以管理员身份运行的游戏；下次启用宠物时请求 UAC 授权", "窗口与直播", "管理员 UAC 游戏 提权"},
	{"mascot/以管理员身份重启", "以管理员身份重启宠物", "仅用于以管理员身份运行的游戏；不会影响输入法服务权限", "窗口与直播", "管理员 UAC 重启 游戏"},
	{"mascot/定时语音提醒", "定时语音提醒", "按分钟间隔使用系统本地语音朗读提醒内容，不联网；内容留空时跳过朗读", "定时语音提醒", "语音 提醒 喝水 久坐 定时 TTS"},
	{"mascot/文字提醒", "文字提醒", "到点时在小猫上方弹出不抢焦点、点击穿透的文字气泡，约 10 秒后自动消失", "定时语音提醒", "气泡 文字 弹窗"},
	{"mascot/提醒间隔", "提醒间隔（分钟）", "范围 1–1440 分钟，默认 30 分钟；提醒后自动重新计时", "定时语音提醒", "间隔 分钟 周期"},
	{"mascot/提醒内容", "提醒内容", "到点朗读并显示的文字；留空时跳过朗读", "定时语音提醒", "文案 内容 朗读"},
	{"mascot/允许 AI 接入", "允许 AI 接入（MCP）", "内置无依赖 stdio MCP 服务；关闭后工具调用会返回明确提示", "AI 助手接入（MCP）", "MCP AI 智能体 捏猫 照片"},
	{"mascot/MCP 客户端", "MCP 客户端配置", "选择常用 AI 工具并一键复制 stdio MCP 配置", "AI 助手接入（MCP）", "Qoder Claude Cursor Codex Windsurf VS Code TRAE Antigravity 复制"},
}

var settingsByID = func() map[string]settingItem {
	items := make(map[string]settingItem, len(settingsItems))
	for _, item := range settingsItems {
		items[item.ID] = item
	}
	return items
}()

func setting(id string) settingItem {
	item, ok := settingsByID[id]
	if !ok {
		panic("unknown setting: " + id)
	}
	return item
}

func pageName(id string) string {
	for _, page := range pages {
		if page.ID == id {
			return page.Name
		}
	}
	return id
}

func findSettings(query string) []settingItem {
	terms := strings.Fields(strings.ToLower(query))
	var found []settingItem
	if len(terms) == 0 {
		return found
	}
	for _, item := range settingsItems {
		page, _, _ := strings.Cut(item.ID, "/")
		text := strings.ToLower(pageName(page) + " " + item.Title + " " + item.Description + " " + item.Section + " " + item.Keywords)
		match := true
		for _, term := range terms {
			if !strings.Contains(text, term) {
				match = false
				break
			}
		}
		if match {
			found = append(found, item)
		}
	}
	return found
}

// quickCommand 是可在搜索栏中直接键盘执行的常用操作指令。
type quickCommand struct {
	id, title, description, keywords string
	available                        func(*settings) bool
	run                              func(*settings)
}

func (s *settings) quickCommands() []quickCommand {
	mascotTitle := "开启宠物"
	if s.mascotSettings.Enabled {
		mascotTitle = "关闭宠物"
	}
	return []quickCommand{
		{
			id: "cmd/toggle-mode", title: "切换中文 / 英文", description: "立即切换当前中英文输入状态",
			keywords:  "中英 切换 状态 mode english chinese",
			available: func(s *settings) bool { return s.loaded && s.statusErr == "" && s.status.Ready },
			run: func(s *settings) {
				prev := s.status.Mode
				next := "english"
				if prev == "english" {
					next = "chinese"
				}
				s.runOptimistic(op("toggle_mode"), func() { s.status.Mode = next }, func() { s.status.Mode = prev })
			},
		},
		{
			id: "cmd/toggle-punct", title: "切换中文 / 英文标点", description: "立即切换全角中文标点与半角英文标点",
			keywords:  "标点 切换 punct",
			available: func(s *settings) bool { return s.loaded && s.statusErr == "" && s.status.Ready },
			run: func(s *settings) {
				prev := s.config.FullwidthPunct
				s.runOptimistic(command("toggle_punct"), func() { s.config.FullwidthPunct = !prev }, func() { s.config.FullwidthPunct = prev })
			},
		},
		{
			id: "cmd/toggle-traditional", title: "切换简体 / 繁体", description: "立即切换简体与繁体输出",
			keywords:  "简繁 繁體 简体 繁体 切换 traditional",
			available: func(s *settings) bool { return s.loaded && s.statusErr == "" && s.status.Ready },
			run: func(s *settings) {
				prev := s.config.Traditional
				s.runOptimistic(command("toggle_traditional"), func() { s.config.Traditional = !prev }, func() { s.config.Traditional = prev })
			},
		},
		{
			id: "cmd/theme-light", title: "切换到浅色主题", description: "设置窗口、候选窗与状态提示使用浅色外观",
			keywords:  "主题 浅色 日间 light theme",
			available: func(s *settings) bool { return s.loaded && s.config.ThemeMode != "light" },
			run:       func(s *settings) { s.switchThemeWithUndo("light", "已切换为浅色主题") },
		},
		{
			id: "cmd/theme-dark", title: "切换到深色主题", description: "设置窗口、候选窗与状态提示使用深色外观",
			keywords:  "主题 深色 暗色 夜间 dark theme",
			available: func(s *settings) bool { return s.loaded && s.config.ThemeMode != "dark" },
			run:       func(s *settings) { s.switchThemeWithUndo("dark", "已切换为深色主题") },
		},
		{
			id: "cmd/theme-system", title: "主题跟随系统", description: "随 Windows 浅色或深色模式自动切换",
			keywords:  "主题 跟随系统 自动 system theme",
			available: func(s *settings) bool { return s.loaded && s.config.ThemeMode != "system" && s.config.ThemeMode != "" },
			run:       func(s *settings) { s.switchThemeWithUndo("system", "主题已设为跟随系统") },
		},
		{
			id: "cmd/toggle-mascot", title: mascotTitle, description: "立即开启或关闭桌面 3D 宠物",
			keywords: "宠物 桌宠 小猫 哈基米 开启 关闭 隐藏 mascot",
			run: func(s *settings) {
				if !s.mascotLoaded {
					s.loadMascot()
				}
				previous := s.mascotSettings
				next := previous
				next.Enabled = !previous.Enabled
				if next.Enabled {
					next.Visible = true
				}
				s.saveMascotSettings(next)
				msg := "已关闭宠物"
				if next.Enabled {
					msg = "已开启宠物"
				}
				s.setUndo(msg, func() { s.saveMascotSettings(previous) })
			},
		},
		{
			id: "cmd/reload", title: "重新载入设置和词库", description: "立即通知输入法服务重载配置与词库",
			keywords:  "重载 刷新 词库 设置 reload",
			available: func(s *settings) bool { return s.statusErr == "" },
			run: func(s *settings) {
				s.run(op("reload"))
				s.notice = "已请求重新载入设置和词库"
			},
		},
		{
			id: "cmd/check-updates", title: "检查软件更新", description: "检查是否有新版 FreeType 可用",
			keywords:  "更新 升级 新版本 update",
			available: func(s *settings) bool { return s.onCheckUpdates != nil && !s.updateStatus.Busy },
			run: func(s *settings) {
				s.onCheckUpdates()
				s.page = "about"
				s.notice = "正在检查更新"
			},
		},
	}
}

func (s *settings) switchThemeWithUndo(mode, message string) {
	previous := s.config.ThemeMode
	s.config.ThemeMode = mode
	s.saveConfig()
	s.setUndo(message, func() {
		s.config.ThemeMode = previous
		s.saveConfig()
	})
}

func (s *settings) findCommands(query string) []quickCommand {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil
	}
	var matched []quickCommand
	for _, cmd := range s.quickCommands() {
		if cmd.available != nil && !cmd.available(s) {
			continue
		}
		text := strings.ToLower("指令 " + cmd.title + " " + cmd.description + " " + cmd.keywords)
		ok := true
		for _, term := range terms {
			if !strings.Contains(text, term) {
				ok = false
				break
			}
		}
		if ok {
			matched = append(matched, cmd)
		}
	}
	return matched
}

func (s *settings) searchField(c *ui.Context) {
	if s.settingQuery != s.lastSearchQuery {
		s.lastSearchQuery = s.settingQuery
		s.searchSelected = 0
		s.searchScroll.Y = 0
		s.revealResult = false
	}
	ui.Column(c).FillWidth().Children(func() {
		search := settingSearch(c, &s.settingQuery).Bind(&s.searchHandle).Label("搜索全部设置").Placeholder("搜索设置").KeyShortcuts(ui.Cmd, ui.KeyK).Tooltip("Ctrl+K 或 Ctrl+F").FillWidth()
		// SearchField 外层是包装容器，使用 OnSubmit 与子树 OnShortcut 接住 Enter/方向键/Esc。
		search.OnShortcut(0, ui.KeyDown, func() {
			total := len(s.findCommands(s.settingQuery)) + len(findSettings(s.settingQuery))
			if total > 0 {
				s.searchSelected = (s.searchSelected + 1) % total
				s.revealResult = true
			}
		})
		search.OnShortcut(0, ui.KeyUp, func() {
			total := len(s.findCommands(s.settingQuery)) + len(findSettings(s.settingQuery))
			if total > 0 {
				s.searchSelected = (s.searchSelected - 1 + total) % total
				s.revealResult = true
			}
		})
		search.OnShortcut(0, ui.KeyEscape, func() {
			s.settingQuery = ""
			s.searchSelected = 0
		})
		search.OnSubmit(func() {
			cmds := s.findCommands(s.settingQuery)
			found := findSettings(s.settingQuery)
			total := len(cmds) + len(found)
			if total == 0 {
				return
			}
			idx := clampSearchIndex(s.searchSelected, total)
			if idx < len(cmds) {
				cmds[idx].run(s)
				s.settingQuery = ""
				s.searchSelected = 0
				return
			}
			s.locateSetting(found[idx-len(cmds)])
			s.searchSelected = 0
		})
	})
}

func clampSearchIndex(idx, total int) int {
	if total <= 0 || idx < 0 {
		return 0
	}
	if idx >= total {
		return total - 1
	}
	return idx
}

func (s *settings) searchPage(c *ui.Context) {
	cmds := s.findCommands(s.settingQuery)
	found := findSettings(s.settingQuery)
	total := len(cmds) + len(found)
	if total == 0 {
		section(c, "", func() {
			row(c, "没有找到相关设置", "试试更短的关键词，或从侧边栏选择设置页面", func() {
				if actionButton(c, "清空搜索").Clicked() {
					s.settingQuery = ""
					s.searchSelected = 0
				}
			})
		})
		return
	}
	selected := clampSearchIndex(s.searchSelected, total)
	if len(cmds) > 0 {
		ui.Column(c).Gap(space3).Margin(space4, 0, 0, 0).Children(func() {
			ui.Textf(c, "快捷指令 %d 项", len(cmds)).TextColor(colors(c).muted).FontFeatures("tnum").Padding(0, rowInset)
			panel(c).Padding(space1, 0).Children(func() {
				ui.Column(c).FillWidth().Children(func() {
					for i, cmd := range cmds {
						if i > 0 {
							insetDivider(c)
						}
						s.commandResult(c, cmd, i == selected)
					}
				})
			})
		})
	}
	if len(found) == 0 {
		return
	}
	// 全部结果放在一块面板里，用细线分隔，不给每条结果单独画卡片。
	ui.Column(c).Gap(space3).Margin(space4, 0, 0, 0).Children(func() {
		ui.Textf(c, "找到 %d 项", len(found)).TextColor(colors(c).muted).FontFeatures("tnum").Padding(0, rowInset)
		panel(c).Padding(space1, 0).Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				for i, item := range found {
					if i > 0 {
						insetDivider(c)
					}
					s.searchResult(c, item, len(cmds)+i == selected)
				}
			})
		})
	})
}

func (s *settings) resultButton(c *ui.Context, id, label string, active bool) ui.Element {
	result := ui.ButtonBase(c.Key(id)).Padding(space4, rowInset).FillWidth().AlignItems(ui.Start).
		Cursor(ui.CursorPointer).Label(label)
	rowHighlight(c, result, active, highlightOuterX, highlightOuterX)
	if active && s.revealResult {
		result.ScrollIntoView()
		s.revealResult = false
	}
	return result
}

func (s *settings) commandResult(c *ui.Context, cmd quickCommand, active bool) {
	result := s.resultButton(c, cmd.id, "执行指令 "+cmd.title, active)
	result.Children(func() {
		ui.Row(c).FillWidth().Gap(space3).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(space1).Children(func() {
				ui.Row(c).Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
					ui.Text(c, cmd.title).FontWeight(600).Wrap()
					statusPill(c, "快捷指令", pillNeutral)
				})
				if cmd.description != "" {
					caption(c, cmd.description)
				}
			})
			caption(c, "Enter")
		})
	})
	if result.Clicked() {
		cmd.run(s)
		s.settingQuery = ""
		s.searchSelected = 0
	}
}

// searchResult 是一条搜索结果：标题后跟所在页面与分组，下面是说明。
// 使用原生按钮的 Tab、Enter、Space 和焦点环，而不是仅响应鼠标的容器。
func (s *settings) searchResult(c *ui.Context, item settingItem, active bool) {
	page, _, _ := strings.Cut(item.ID, "/")
	result := s.resultButton(c, item.ID, "定位 "+pageName(page)+" / "+item.Title, active)
	result.Children(func() {
		ui.Column(c).FillWidth().Gap(space1).Children(func() {
			ui.Row(c).Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, item.Title).FontWeight(600).Wrap()
				breadcrumb := pageName(page)
				if item.Section != "" && item.Section != breadcrumb {
					breadcrumb += " · " + item.Section
				}
				caption(c, breadcrumb)
			})
			if item.Description != "" {
				caption(c, item.Description)
			}
		})
	})
	if result.Clicked() {
		s.locateSetting(item)
	}
}

func (s *settings) locateSetting(item settingItem) {
	page, _, _ := strings.Cut(item.ID, "/")
	s.page, s.settingQuery, s.locatedSetting, s.revealSetting = page, "", item.ID, true
	if page == "learned" && !s.wordsLoaded {
		s.loadWords()
	}
}

func (s *settings) showSetting(id string) bool { return s.locatedSetting == id }

// 定位隐藏选项只改变显示，不替用户打开它的前提开关。
func (s *settings) unavailableReason(id string) string {
	switch id {
	case "candidates/整句编辑区位置":
		if !s.config.SentenceEditor {
			return "请先开启整句编辑区"
		}
	case "candidates/选中底色块", "candidates/自定义配色":
		if s.config.CandidateStyle != "custom" {
			return "请先将候选皮肤设为「自定义配色」"
		}
	case "general/自定义代理前缀":
		if s.proxySelection != "custom" {
			return "请先将更新与下载代理设为「自定义代理」"
		}
	case "voice/长按时长":
		if !s.config.VoiceMouseHold {
			return "请先开启鼠标长按"
		}
	case "voice/AI 服务商", "voice/AI 接口地址", "voice/AI 密钥", "voice/AI 模型", "voice/AI 预设", "voice/自定义 AI 提示词", "voice/AI 接口形态", "voice/附带当前程序名", "voice/附带窗口标题", "voice/选区语音改写", "voice/选区 AI 快捷键", "voice/按应用 AI 规则":
		if !s.config.VoiceAiEnabled {
			return "请先开启 AI 后处理"
		}
	case "features/显示的候选", "features/日期格式":
		if !s.config.DateTime {
			return "请先开启日期时间"
		}
	case "features/符号候选":
		if !s.config.SymbolSuggest {
			return "请先开启中文名称输入符号"
		}
	case "typing/双拼方案":
		if !s.config.Shuangpin {
			return "请先开启双拼，再选择方案"
		}
	case "typing/双拼展示键位":
		if !s.config.Shuangpin {
			return "请先开启双拼"
		}
	case "typing/按错键纠错", "typing/纠错类型", "typing/纠错标记":
		if s.config.Shuangpin {
			return "按错键纠错仅全拼可用"
		}
		if id != "typing/按错键纠错" && !s.config.TypoCorrection {
			return "请先开启按错键纠错"
		}
	case "typing/模糊音分组":
		if !s.config.Fuzzy {
			return "请先开启模糊音，再选择分组"
		}
	case "typing/数字标点保持半角":
		if !s.config.FullwidthPunct {
			return "请先开启中文标点"
		}
	case "typing/数字后例外保持全角":
		if !s.config.FullwidthPunct {
			return "请先开启中文标点"
		}
		if !s.config.DigitHalfwidthPunct {
			return "请先开启数字标点保持半角"
		}
	case "typing/数字后保持全角的标点":
		if !s.config.FullwidthPunct {
			return "请先开启中文标点"
		}
		if !s.config.DigitHalfwidthPunct {
			return "请先开启数字标点保持半角"
		}
		if !s.config.DigitPunctExceptions {
			return "请先开启数字后例外保持全角"
		}
	case "typing/双按减号输入":
		if !s.config.SymbolInput {
			return "请先开启保留英文连接串"
		}
	case "typing/汉字和字母之间", "typing/汉字和数字之间":
		if !s.config.Autospace {
			return "请先开启中英文之间自动加空格"
		}
	case "general/自动隐藏":
		if !s.config.StatusBar {
			return "请先开启悬浮状态栏"
		}
	case "general/提示位置":
		if !s.config.HintOnToggle && !s.config.HintOnFocus {
			return "请先开启切换状态或切换输入框提示"
		}
	case "general/中英文状态":
		if s.config.DefaultMode == "global" {
			return "默认状态为全局时，所有应用共用中英文状态"
		}
	case "features/指定软件规则", "features/指定软件规则列表":
		if !s.config.AppPresets {
			return "请先开启指定软件自动切换"
		}
	case "features/清空剪贴板历史":
		if !s.config.ClipboardHistory {
			return "请先开启记录剪贴板历史"
		}
	case "sync/上传与恢复", "sync/自动同步", "sync/同步计划", "sync/备份加密", "sync/备份密码":
		if !s.sync.Enabled {
			return "请先启用云端同步"
		}
	case "features/双击空格键选词":
		if !s.config.PredictNext || !s.config.PredictSpace {
			return "请先开启空格选联想词"
		}
	case "features/仅主键盘数字键选词":
		if !s.config.PredictNext || !s.config.PredictDigits {
			return "请先开启数字键选联想词"
		}
	case "features/数字键选联想词", "features/空格选联想词", "features/左右方向键选联想词":
		if !s.config.PredictNext {
			return "请先开启上屏联想"
		}
	case "mascot/显示宠物", "mascot/窗口位置":
		if !s.mascotSettings.Enabled {
			return "请先启用宠物"
		}
	case "mascot/抠像背景":
		if !s.mascotSettings.StreamGreenScreen {
			return "请先开启直播绿幕"
		}
	case "mascot/文字提醒", "mascot/提醒间隔", "mascot/提醒内容":
		if !s.mascotSettings.ReminderEnabled {
			return "请先开启定时语音提醒"
		}
	case "mascot/候选窗方位", "mascot/初始距离", "mascot/跟随位置", "mascot/消失后等待":
		if s.mascotSettings.DisplayMode == "resident" {
			return "请先选择随候选窗出现的显示模式"
		}
	case "mascot/常驻右键操作":
		if s.mascotSettings.DisplayMode == "candidate" {
			return "仅常驻桌面或随候选窗出现＋常驻模式可用"
		}
	case "mascot/MCP 客户端":
		if !s.mascotSettings.MCPEnabled {
			return "请先开启允许 AI 接入（MCP）"
		}
	}
	return ""
}

func (s *settings) settingBlock(c *ui.Context, id string, content func()) {
	s.settingBlockWithInset(c, id, -highlightPadX, -highlightPadX, content)
}

// settingPanelBlock 用于左右无内边距的面板（如列表面板与状态卡），定位底色块向内缩进
// highlightOuterX（8px），避免被面板裁剪成贴边色带。
func (s *settings) settingPanelBlock(c *ui.Context, id string, content func()) {
	s.settingBlockWithInset(c, id, highlightOuterX, highlightOuterX, content)
}

func (s *settings) settingBlockWithInset(c *ui.Context, id string, left, right float32, content func()) {
	item := s.settingItem(id)
	block := ui.Column(c.Key(id)).FillWidth().Label("设置项：" + item.Title)
	chosen := s.locatedSetting == id
	if chosen {
		block.Bind(&s.locatedHandle)
		rowHighlight(c, block, true, left, right)
	}
	reason := s.unavailableReason(id)
	block.Children(func() {
		if reason == "" {
			content()
		} else {
			ui.Column(c).FillWidth().Disabled(true).Children(content)
		}
		if chosen && reason != "" {
			caption(c, reason).Padding(0, 0, space3, 0)
		}
	})
	if chosen && s.revealSetting {
		block.ScrollIntoView(ui.ScrollIntoViewOptions{Align: ui.Center})
		s.revealSetting = false
	}
}

func (s *settings) settingRow(c *ui.Context, id string, control func()) {
	item := s.settingItem(id)
	s.settingBlock(c, id, func() { row(c, item.Title, item.Description, control) })
}

func (s *settings) settingRowValue(c *ui.Context, id, value string, control func()) {
	s.settingBlock(c, id, func() { row(c, setting(id).Title, value, control) })
}

func (s *settings) settingSubRow(c *ui.Context, id string, control func()) {
	item := s.settingItem(id)
	s.settingBlock(c, id, func() { subRow(c, item.Title, item.Description, control) })
}

func (s *settings) settingSwitch(c *ui.Context, id string, sub bool, value *bool) bool {
	item := s.settingItem(id)
	changed := false
	s.settingBlock(c, id, func() { changed = switchLine(c, item.Title, item.Description, value, sub) })
	return changed
}
