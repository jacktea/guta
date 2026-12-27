package desktop

// Locale identifiers supported by Guta's native desktop shell.
const (
	LocaleZH = "zh-CN"
	LocaleEN = "en-US"
)

// Theme mode identifiers for the native desktop shell.
const (
	ThemeModeSystem = "system"
	ThemeModeLight  = "light"
	ThemeModeDark   = "dark"
)

// UITexts holds all user-facing strings for the native desktop shell.
// Strongly typed fields guarantee zh-CN and en-US stay in complete parity.
type UITexts struct {
	// Common
	Close  string
	Cancel string
	Browse string
	Delete string
	Accept string
	Reject string
	Save   string
	Or     string

	// Ribbon & Explorer
	ToggleSidebar       string
	ExpandSidebar       string
	Search              string
	NewNote             string
	NewFolder           string
	NewDrawing          string
	ImportEllipsis      string
	ExportEllipsis      string
	SyncNow             string
	Conflicts           string
	Proposals           string
	Trash               string
	AIChat              string
	VaultSettings       string
	ExplorerTitle       string
	CollapseExpandAll   string
	NodeActions         string
	SwitchVault         string
	NoVaultShort        string
	NoFolderOpen        string
	WelcomeSidebarTip   string
	EmptyVault          string
	NotePlaceholder     string
	FolderPlaceholder   string
	CreateNote          string
	CreateFolder        string
	CreateInRoot        string
	CreateInFolderFmt   string
	UntitledNote        string
	UntitledFolder      string
	UntitledDrawing     string
	DocTitlePlaceholder string

	// Context menu
	CtxNewNoteHere     string
	CtxNewFolderHere   string
	CtxNewDrawingHere  string
	CtxNewChildNote    string
	CtxNewChildFolder  string
	CtxNewChildDrawing string
	CtxRename          string
	CtxNodeActions     string
	CtxDelete          string

	// Tabs & Workspace
	NewTab             string
	ScrollTabsLeft     string
	ScrollTabsRight    string
	TabListMenu        string
	CloseOtherTabs     string
	CloseAllTabs       string
	NoOpenTabs         string
	ToggleView         string
	ToggleAISidebar    string
	CloseTabPrefix     string
	NoFileOpen         string
	CreateNewNoteHint  string
	GoToFileHint       string
	StatusShortcutHint string
	Backlinks          string
	DocMoreActions     string
	ExportDoc          string
	ExportAnnotatedPDF string
	MarkdownModeSource string
	MarkdownModeSplit  string
	MarkdownModeRead   string
	DocAiSubmenu       string
	DocAiRewrite       string
	DocAiPolish        string
	DocAiExpand        string
	DocAiShorten       string
	DocAiTone          string
	DocAiFixGrammar    string
	DocAiStructurize   string
	DocAiDraft         string

	// Welcome Empty State
	WelcomeTitle      string
	WelcomeSubtitle   string
	OpenFolderTitle   string
	OpenFolderDesc    string
	OpenBtn           string
	CreateVaultTitle  string
	CreateVaultDesc   string
	CreateBtn         string
	EnterPathManually string

	// Sync Status
	SyncNotConfigured string

	// Command Palette
	PaletteTitle       string
	PalettePlaceholder string
	PaletteEmpty       string

	// Settings Dialog
	SettingsTitle         string
	SettingsNavVault      string
	SettingsNavAI         string
	SettingsNavSync       string
	SettingsNavExport     string
	SettingsNavGC         string
	SettingsNavAppearance string

	VaultSectionDesc     string
	VaultRecentTitle     string
	VaultRecentEmpty     string
	VaultActiveBadge     string
	VaultSwitchBtn       string
	VaultRemoveBtn       string
	VaultOpenOtherBtn    string
	VaultCreateOtherBtn  string
	VaultManageBtn       string
	VaultPathLabel       string
	VaultPathHint        string
	CreateVaultBtn       string
	SwitchVaultBtn       string
	WebDAVSectionTitle   string
	WebDAVURLLabel       string
	WebDAVUserLabel      string
	WebDAVPasswordLabel  string
	WebDAVSaveBtn        string
	WebDAVConfirmBtn     string
	SyncAllOfflineToggle string
	SyncAllOfflineHint   string
	TypstSectionTitle    string
	TypstBinLabel        string
	TypstBinHint         string
	TypstSaveBtn         string
	TypstProbeBtn        string
	TypstDownloadBtn     string
	GCSectionTitle       string
	GCSectionDesc        string
	GCSafetyDaysLabel    string
	GCSaveDaysBtn        string
	GCCleanupBtn         string

	AppearanceSectionTitle string
	LanguageLabel          string
	LanguageDesc           string
	LanguageZH             string
	LanguageEN             string
	ThemeLabel             string
	ThemeDesc              string
	ThemeSystem            string
	ThemeLight             string
	ThemeDark              string
	ThemeGalleryTitle      string
	ThemeGalleryDesc       string
	ThemeBuiltinBadge      string
	ThemeCustomBadge       string
	ThemeActiveBadge       string
	ThemeLightPairBadge    string
	ThemeDarkPairBadge     string
	ThemeSystemPairHintFmt string
	ThemeSetLightPair      string
	ThemeSetDarkPair       string
	ThemeCustomSection     string
	ThemeCustomDesc        string
	ThemeImportBtn         string
	ThemeExportTplBtn      string
	ThemeOpenDirBtn        string
	ThemeReloadBtn         string
	ThemeDeleteBtn         string
	ThemeDirLabelFmt       string

	// AI Sidebar & Provider Dialog
	AITitle             string
	AINewChat           string
	AISettings          string
	AIClose             string
	AINoProvider        string
	AIDocChip           string
	AISelChip           string
	AIAutoChip          string
	AIClearSel          string
	AISelCountFmt       string
	AIRoleUser          string
	AIRoleAssistant     string
	AIStatusStreaming   string
	AIStatusAborted     string
	AIStatusError       string
	AIContextAttached   string
	AIToolShowDetails   string
	AIToolHideDetails   string
	AIToolRunning       string
	AIToolSucceeded     string
	AIToolFailed        string
	AIProposalPending   string
	AIProposalAccepted  string
	AIProposalRejected  string
	AIProposalOpenDiff  string
	AIInputPlaceholder  string
	AIStop              string
	AISend              string
	AIProviderTitle     string
	AIProviderDesc      string
	AIProviderName      string
	AIProviderType      string
	AIProviderBaseURL   string
	AIProviderModel     string
	AIProviderTemp      string
	AIProviderMaxTokens string
	AIProviderAPIKey    string
	AIProviderSave      string
	AIProviderNew       string
	AIProviderListTitle string
	AIProviderAutoApply string
	AIProviderEdit      string
	AIProviderUse       string
	AIProviderDelete    string
	AIAutoApplyOn       string
	AIAutoApplyOff      string
	AIProviderSavedMsg  string
	AIProviderActiveTag string

	// Other Dialogs
	ConflictsTitle      string
	ConflictsDesc       string
	OpenMerge           string
	ProposalsTitle      string
	ProposalsDesc       string
	Review              string
	NodeActionsTitle    string
	NodeTitleLabel      string
	NodeParentLabel     string
	NodeSortLabel       string
	Rename              string
	Move                string
	SetSort             string
	TrashTitle               string
	TrashDesc                string
	TrashBack                string
	TrashSearchPlaceholder   string
	TrashFilterAll           string
	TrashFilterDoc           string
	TrashFilterFolder        string
	TrashFilterMarkdown      string
	TrashFilterDrawing       string
	TrashFilterFile          string
	TrashColName             string
	TrashColLocation         string
	TrashColDeletedAt        string
	TrashColActions          string
	TrashRootLocation        string
	TrashParentDeletedTag    string
	TrashExpiredTag          string
	TrashRemainingDaysFmt    string
	TrashDeletedToday        string
	TrashDeletedDaysAgoFmt   string
	TrashSelectedCountFmt    string
	TrashSelectAll           string
	TrashSelectItemFmt       string
	TrashRestoreSelected     string
	TrashDeleteSelected      string
	TrashClearSelection      string
	TrashDeletePermanently   string
	TrashEmptyState          string
	TrashEmptyStateDesc      string
	TrashNoMatch             string
	TrashNoVault             string
	TrashItemCountFmt        string
	TrashConfirmDeleteTitle  string
	TrashConfirmEmptyTitle   string
	TrashConfirmExpiredTitle string
	TrashConfirmCountFmt     string
	TrashConfirmIrreversible string
	TrashConfirmSyncWarn     string
	TrashConfirmOrphanFmt    string
	TrashConfirmBtn          string
	TrashBatchRestoreTitle   string
	TrashBatchRestoreDescFmt string
	TrashRestoreBtn          string
	RestorePrefix            string
	EmptyTrash               string
	PurgeExpired             string
	ImportTitle         string
	ImportDesc          string
	ImportBtn           string
	ImportConvertOption string
	ExportTitle          string
	ExportDesc           string
	ExportOutLabel       string
	ExportFormatMD       string
	ExportFormatPDF      string
	ExportFormatDOCX     string
	ExportSaveTitleFmt   string
	ExportFilterMD       string
	ExportFilterPDF      string
	ExportFilterDOCX     string
	ExportFilterZIP      string
	ExportNoTarget       string
	ExportUnsupportedDoc string
	RestoreTitle        string
	RestoreAncestors    string
	RestoreToRoot       string
	KeepLocal           string
	TakeRemote          string
	SaveAsCopy          string
	AcceptRemoteDelete  string
	ConfirmMerge        string
	ConflictMergeTitle  string
	ProposalReviewTitle string
	AcceptProposal      string

	// Generic file card + External Edit Copy
	FileCardFileName        string
	FileCardMimeType        string
	FileCardSize            string
	FileCardSHA256          string
	FileCardDocType         string
	FileCardExtractedText   string
	FileCardNoExtractedText string
	FileCardOpenBtn         string
	FileCardWritebackBtn    string
	FileCardReplaceBtn      string
	FileCardExportBtn       string
	FileCardConvertBtn      string
	FileCardExternalChanged string
	ExternalEditChangedFmt  string

	// Static site publish dialog & local preview
	PublishRibbonTooltip        string
	PublishRibbonActiveTooltip  string
	PublishMenuItem             string
	PublishCommandDesc          string
	PublishDialogTitle          string
	PublishDialogDesc           string
	PublishTitleLabel           string
	PublishTitlePlaceholder     string
	PublishSubtitleLabel        string
	PublishSubtitlePlaceholder  string
	PublishLocaleLabel          string
	PublishLocaleZH             string
	PublishLocaleEN             string
	PublishThemeModeLabel       string
	PublishLightThemeLabel      string
	PublishDarkThemeLabel       string
	PublishScopeLabel           string
	PublishScopeEntireVault     string
	PublishHomeLabel            string
	PublishHomeAuto             string
	PublishExcludeTagsLabel     string
	PublishExcludeTagsHint      string
	PublishIncludePDFAnnLabel   string
	PublishOutputDirLabel       string
	PublishOutputDirPlaceholder string
	PublishOutputDirMissingFmt  string
	PublishSaveConfigBtn        string
	PublishBuildBtn             string
	PublishPreviewBtn           string
	PublishRebuildPreviewBtn    string
	PublishOpenBrowserBtn       string
	PublishStopPreviewBtn       string
	PublishOpenDirBtn           string
	PublishPreviewRunningFmt    string
	PublishPreviewZeroConfigTip string
	PublishRunningLabel         string
	PublishConfigSavedMsg       string
	PublishResultTitle          string
	PublishStatsDocsFmt         string
	PublishStatsObjectsFmt      string
	PublishStatsSizeFmt         string
	PublishStatsPDFJSYes        string
	PublishStatsPDFJSNo         string
	PublishWarningsFmt          string
	PublishForceTitle           string
	PublishForceDescFmt         string
	PublishForcePreserveNote    string
	PublishForceConfirmBtn      string
	PublishForceChooseOtherBtn  string
}

var zhCNTexts = UITexts{
	Close:  "关闭",
	Cancel: "取消",
	Browse: "浏览...",
	Delete: "删除",
	Accept: "接受",
	Reject: "拒绝",
	Save:   "保存",
	Or:     "或",

	ToggleSidebar:       "收起侧栏",
	ExpandSidebar:       "展开侧栏",
	Search:              "快速切换 / 搜索 (⌘P)",
	NewNote:             "新建文档",
	NewFolder:           "新建文件夹",
	NewDrawing:          "新建画板",
	ImportEllipsis:      "导入...",
	ExportEllipsis:      "导出",
	SyncNow:             "立即同步",
	Conflicts:           "同步冲突",
	Proposals:           "待审提案",
	Trash:               "回收站",
	AIChat:              "AI 助手",
	VaultSettings:       "设置",
	ExplorerTitle:       "文件浏览",
	CollapseExpandAll:   "全部折叠 / 展开",
	NodeActions:         "节点操作",
	SwitchVault:         "切换仓库",
	NoVaultShort:        "未打开仓库",
	NoFolderOpen:        "尚未打开目录",
	WelcomeSidebarTip:   "请在右侧打开或新建本地仓库",
	EmptyVault:          "空仓库",
	NotePlaceholder:     "输入文档标题...",
	FolderPlaceholder:   "输入文件夹名称...",
	CreateNote:          "创建文档",
	CreateFolder:        "创建文件夹",
	CreateInRoot:        "将创建在根目录",
	CreateInFolderFmt:   "将创建在 “%s/” 下",
	UntitledNote:        "未命名",
	UntitledFolder:      "未命名文件夹",
	UntitledDrawing:     "未命名画板",
	DocTitlePlaceholder: "未命名",

	CtxNewNoteHere:     "在此新建文档",
	CtxNewFolderHere:   "在此新建文件夹",
	CtxNewDrawingHere:  "在此新建画板",
	CtxNewChildNote:    "新建子文档",
	CtxNewChildFolder:  "新建子文件夹",
	CtxNewChildDrawing: "新建子画板",
	CtxRename:          "重命名",
	CtxNodeActions:     "重命名 / 移动 / 排序...",
	CtxDelete:          "移至回收站",

	NewTab:             "新建标签",
	ScrollTabsLeft:     "向左滚动标签",
	ScrollTabsRight:    "向右滚动标签",
	TabListMenu:        "打开的标签页",
	CloseOtherTabs:     "关闭其他标签页",
	CloseAllTabs:       "全部关闭",
	NoOpenTabs:         "暂无打开的标签页",
	ToggleView:         "切换视图",
	ToggleAISidebar:    "开关 AI 侧栏",
	CloseTabPrefix:     "关闭 ",
	NoFileOpen:         "未打开文件",
	CreateNewNoteHint:  "新建文档 (⌘T)",
	GoToFileHint:       "快速切换 / 搜索 (⌘P)",
	StatusShortcutHint: "⌘P 搜索 · ⌘T 新建 · ⌘S 保存",
	Backlinks:          "双链",
	DocMoreActions:     "文档操作",
	ExportDoc:          "导出",
	ExportAnnotatedPDF: "导出带批注 PDF",
	MarkdownModeSource: "源码",
	MarkdownModeSplit:  "分屏",
	MarkdownModeRead:   "阅读",
	DocAiSubmenu:       "整篇文档 AI 操作",
	DocAiRewrite:       "全文重写 / 改写",
	DocAiPolish:        "全文润色",
	DocAiExpand:        "全文扩写",
	DocAiShorten:       "全文精简",
	DocAiTone:          "全文调整语气",
	DocAiFixGrammar:    "全文语法纠错",
	DocAiStructurize:   "全文结构化排版",
	DocAiDraft:         "全文按指令重写",

	WelcomeTitle:      "欢迎使用 Guta",
	WelcomeSubtitle:   "本地优先的知识库与富文本写作空间",
	OpenFolderTitle:   "打开本地文件夹",
	OpenFolderDesc:    "选择已有目录作为 Guta 仓库。",
	OpenBtn:           "打开...",
	CreateVaultTitle:  "新建仓库",
	CreateVaultDesc:   "选择一个空目录初始化新的知识库。",
	CreateBtn:         "创建...",
	EnterPathManually: "手动输入路径",

	SyncNotConfigured: "未配置同步",

	PaletteTitle:       "快速切换",
	PalettePlaceholder: "输入标题或正文关键词搜索...",
	PaletteEmpty:       "没有匹配的文档",

	SettingsTitle:         "设置",
	SettingsNavVault:      "仓库",
	SettingsNavAI:         "AI 模型",
	SettingsNavSync:       "WebDAV 同步",
	SettingsNavExport:     "导出与 Typst",
	SettingsNavGC:         "存储清理",
	SettingsNavAppearance: "外观与语言",

	VaultSectionDesc:     "管理多个本地仓库并随时一键切换；同时保持单个当前激活仓库作为检索、双链与同步边界。",
	VaultRecentTitle:     "已打开的仓库",
	VaultRecentEmpty:     "暂无历史仓库，请在下方打开或新建。",
	VaultActiveBadge:     "当前",
	VaultSwitchBtn:       "切换",
	VaultRemoveBtn:       "移除",
	VaultOpenOtherBtn:    "打开其他仓库...",
	VaultCreateOtherBtn:  "新建仓库...",
	VaultManageBtn:       "管理仓库...",
	VaultPathLabel:       "手动输入仓库目录路径",
	VaultPathHint:        "/path/to/your/vault",
	CreateVaultBtn:       "新建仓库",
	SwitchVaultBtn:       "切换仓库",
	WebDAVSectionTitle:   "WebDAV 同步",
	WebDAVURLLabel:       "WebDAV 地址",
	WebDAVUserLabel:      "用户名",
	WebDAVPasswordLabel:  "密码（仅保存在系统钥匙串，不写入配置文件）",
	WebDAVSaveBtn:        "保存并绑定",
	WebDAVConfirmBtn:     "确认覆盖绑定",
	SyncAllOfflineToggle: "同步全部离线副本",
	SyncAllOfflineHint:   "开启后大体积资产（默认 >5MB）也会在后台自动下载；关闭时仅在打开节点时按需拉取。",
	TypstSectionTitle:    "Typst PDF 导出",
	TypstBinLabel:        "Typst 可执行文件路径（留空自动探测）",
	TypstBinHint:         "自动探测 PATH / Homebrew",
	TypstSaveBtn:         "保存路径",
	TypstProbeBtn:        "重新探测",
	TypstDownloadBtn:     "下载 Typst",
	GCSectionTitle:       "未引用资源清理",
	GCSectionDesc:        "仅清理在当前文档、回收站、提案与冲突中均未引用且超过安全保留期的本地/远端资源。",
	GCSafetyDaysLabel:    "安全保留期（天）",
	GCSaveDaysBtn:        "保存保留期",
	GCCleanupBtn:         "立即清理",

	AppearanceSectionTitle: "外观与语言",
	LanguageLabel:          "界面语言",
	LanguageDesc:           "即时切换桌面界面显示语言。",
	LanguageZH:             "简体中文",
	LanguageEN:             "English",
	ThemeLabel:             "主题模式",
	ThemeDesc:              "选择浅色、深色或跟随系统外观。",
	ThemeSystem:            "跟随系统",
	ThemeLight:             "浅色",
	ThemeDark:              "深色",
	ThemeGalleryTitle:      "主题配色",
	ThemeGalleryDesc:       "切换后会即时应用到主界面、富文本编辑器、Markdown、画板与 PDF 预览组件。",
	ThemeBuiltinBadge:      "内置",
	ThemeCustomBadge:       "自定义",
	ThemeActiveBadge:       "当前",
	ThemeLightPairBadge:    "浅色配对",
	ThemeDarkPairBadge:     "深色配对",
	ThemeSystemPairHintFmt: "跟随系统：浅色用「%s」 · 深色用「%s」",
	ThemeSetLightPair:      "设为浅色配对",
	ThemeSetDarkPair:       "设为深色配对",
	ThemeCustomSection:     "扩展自定义主题",
	ThemeCustomDesc:        "可将 JSON 主题文件放入本地主题目录或直接导入；未填写的配色字段将自动继承默认浅色/深色主题。",
	ThemeImportBtn:         "导入主题 JSON...",
	ThemeExportTplBtn:      "导出示例模板...",
	ThemeOpenDirBtn:        "打开主题目录",
	ThemeReloadBtn:         "刷新列表",
	ThemeDeleteBtn:         "删除",
	ThemeDirLabelFmt:       "主题目录：%s",

	AITitle:             "AI 助手",
	AINewChat:           "新对话",
	AISettings:          "AI 设置",
	AIClose:             "关闭 AI",
	AINoProvider:        "未配置模型服务，点击右上角设置添加",
	AIDocChip:           "当前文档",
	AISelChip:           "选中块",
	AIAutoChip:          "自动应用",
	AIClearSel:          "清除",
	AISelCountFmt:       "已选 %d 块",
	AIRoleUser:          "你",
	AIRoleAssistant:     "AI",
	AIStatusStreaming:   "生成中...",
	AIStatusAborted:     "已停止",
	AIStatusError:       "出错",
	AIContextAttached:   "已附带当前文档 · v%d",
	AIToolShowDetails:   "查看详情",
	AIToolHideDetails:   "收起详情",
	AIToolRunning:       "执行中",
	AIToolSucceeded:     "已完成",
	AIToolFailed:        "失败",
	AIProposalPending:   "待审阅提案",
	AIProposalAccepted:  "已接受",
	AIProposalRejected:  "已拒绝",
	AIProposalOpenDiff:  "打开 Diff 审阅",
	AIInputPlaceholder:  "向 AI 提问或让它协助改写当前笔记...",
	AIStop:              "停止",
	AISend:              "发送",
	AIProviderTitle:     "AI 模型服务设置",
	AIProviderDesc:      "支持多组 OpenAI 兼容接口（含 Ollama）与 Anthropic Messages。API Key 仅保存在系统钥匙串。",
	AIProviderName:      "服务名称",
	AIProviderType:      "协议类型",
	AIProviderBaseURL:   "API Base URL（留空使用默认值）",
	AIProviderModel:     "模型名称",
	AIProviderTemp:      "温度（0–2）",
	AIProviderMaxTokens: "最大输出 Token",
	AIProviderAPIKey:    "API Key（留空保留现有密钥）",
	AIProviderSave:      "保存服务",
	AIProviderNew:       "新增服务",
	AIProviderListTitle: "已配置的服务",
	AIProviderAutoApply: "自动应用修改",
	AIProviderEdit:      "编辑",
	AIProviderUse:       "启用",
	AIProviderDelete:    "删除",
	AIAutoApplyOn:       "已开启",
	AIAutoApplyOff:      "已关闭",
	AIProviderSavedMsg:  "已保存模型服务：%s",
	AIProviderActiveTag: "当前启用",

	ConflictsTitle:      "同步冲突",
	ConflictsDesc:       "远端副本已暂存在 .vault/conflicts 下，本地文件保持未动。",
	OpenMerge:           "打开合并",
	ProposalsTitle:      "待审阅提案",
	ProposalsDesc:       "AI 或外部 Agent 的修改暂存在 .vault/proposals 中，可逐块对比后采纳。",
	Review:              "审阅",
	NodeActionsTitle:    "节点操作",
	NodeTitleLabel:      "标题",
	NodeParentLabel:     "父节点 ID（留空为根目录）",
	NodeSortLabel:       "排序值",
	Rename:              "重命名",
	Move:                "移动",
	SetSort:             "设置排序",
	TrashTitle:               "回收站",
	TrashDesc:                "已删除的内容将保留 30 天以便恢复。",
	TrashBack:                "返回工作区",
	TrashSearchPlaceholder:   "按名称或原位置筛选...",
	TrashFilterAll:           "全部",
	TrashFilterDoc:           "文档",
	TrashFilterFolder:        "文件夹",
	TrashFilterMarkdown:      "Markdown",
	TrashFilterDrawing:       "画板",
	TrashFilterFile:          "文件",
	TrashColName:             "名称",
	TrashColLocation:         "原位置",
	TrashColDeletedAt:        "删除时间 / 剩余保留",
	TrashColActions:          "操作",
	TrashRootLocation:        "根目录",
	TrashParentDeletedTag:    "原目录已删除",
	TrashExpiredTag:          "已过期",
	TrashRemainingDaysFmt:    "剩 %d 天",
	TrashDeletedToday:        "今天",
	TrashDeletedDaysAgoFmt:   "%d 天前",
	TrashSelectedCountFmt:    "已选 %d 项",
	TrashSelectAll:           "全选当前列表",
	TrashSelectItemFmt:       "选择 %s",
	TrashRestoreSelected:     "恢复选中",
	TrashDeleteSelected:      "彻底删除选中",
	TrashClearSelection:      "取消选择",
	TrashDeletePermanently:   "彻底删除",
	TrashEmptyState:          "回收站为空",
	TrashEmptyStateDesc:      "删除的笔记、文件夹和文件会暂存在这里。",
	TrashNoMatch:             "没有符合当前筛选条件的项目",
	TrashNoVault:             "请先打开或创建一个仓库",
	TrashItemCountFmt:        "%d 项",
	TrashConfirmDeleteTitle:  "确认彻底删除",
	TrashConfirmEmptyTitle:   "确认清空回收站",
	TrashConfirmExpiredTitle: "确认清理过期项",
	TrashConfirmCountFmt:     "即将永久删除 %d 项内容：",
	TrashConfirmIrreversible: "此操作不可撤销。",
	TrashConfirmSyncWarn:     "已配置 WebDAV 同步，删除后远端副本也将同步移除。",
	TrashConfirmOrphanFmt:    "注意：选中文件夹下还有 %d 个未选中的已删除子项，删除后子项在恢复时将归入根目录。",
	TrashConfirmBtn:          "确认永久删除",
	TrashBatchRestoreTitle:   "批量恢复选项",
	TrashBatchRestoreDescFmt: "选中的 %d 项内容中，有 %d 项的原父目录仍在回收站。请选择恢复方式：",
	TrashRestoreBtn:          "恢复",
	RestorePrefix:            "恢复 ",
	EmptyTrash:               "清空回收站",
	PurgeExpired:             "清理过期项",
	ImportTitle:         "离线导入",
	ImportDesc:          "导入文件到当前选中节点（或仓库根目录）。默认保留原格式；勾选下方选项可转为 KDoc。",
	ImportBtn:           "开始导入",
	ImportConvertOption: "导入并转为 KDoc（仅 .md / .docx）",
	ExportTitle:          "离线导出",
	ExportDesc:           "将选中文档/文件夹（或当前标签页）导出到目标文件或目录。",
	ExportOutLabel:       "输出路径",
	ExportFormatMD:       "Markdown (.md)",
	ExportFormatPDF:      "PDF (.pdf)",
	ExportFormatDOCX:     "Word (.docx)",
	ExportSaveTitleFmt:   "导出为 %s",
	ExportFilterMD:       "Markdown 文件",
	ExportFilterPDF:      "PDF 文件",
	ExportFilterDOCX:     "Word 文档",
	ExportFilterZIP:      "ZIP 压缩包",
	ExportNoTarget:       "请先选择文档或文件夹",
	ExportUnsupportedDoc: "当前文件暂不支持直接导出（仅支持 KDoc 文档/文件夹）",
	RestoreTitle:        "从回收站恢复",
	RestoreAncestors:    "同时恢复父目录",
	RestoreToRoot:       "恢复到根目录",
	KeepLocal:           "保留本地并推送",
	TakeRemote:          "采用远端",
	SaveAsCopy:          "另存副本",
	AcceptRemoteDelete:  "接受远端删除",
	ConfirmMerge:        "确认合并",
	ConflictMergeTitle:  "冲突合并",
	ProposalReviewTitle: "提案审阅",
	AcceptProposal:      "接受提案",

	FileCardFileName:        "文件名",
	FileCardMimeType:        "类型",
	FileCardSize:            "大小",
	FileCardSHA256:          "SHA-256",
	FileCardDocType:         "文档类型",
	FileCardExtractedText:   "已抽取文本摘要",
	FileCardNoExtractedText: "暂无已抽取文本（后台抽取中或该文件无可提取文本）。",
	FileCardOpenBtn:         "用系统默认应用打开",
	FileCardWritebackBtn:    "同步回写至知识库",
	FileCardReplaceBtn:      "替换原文件",
	FileCardExportBtn:       "导出原文件",
	FileCardConvertBtn:      "转为 KDoc",
	FileCardExternalChanged: "检测到外部编辑副本已保存，可一键同步回写至知识库：",
	ExternalEditChangedFmt:  "检测到外部编辑：%s 已保存，可一键回写至知识库",

	PublishRibbonTooltip:        "发布静态站点",
	PublishRibbonActiveTooltip:  "发布静态站点（本机预览运行中）",
	PublishMenuItem:             "发布为静态站点…",
	PublishCommandDesc:          "将知识库导出为只读静态网站或启动零配置本机预览",
	PublishDialogTitle:          "发布静态站点",
	PublishDialogDesc:           "导出包含目录树、双链、离线搜索与全内置文档类型的自包含只读静态网站（支持任意子路径托管）。",
	PublishTitleLabel:           "站点标题",
	PublishTitlePlaceholder:     "留空默认使用 Vault 目录名",
	PublishSubtitleLabel:        "站点副标题",
	PublishSubtitlePlaceholder:  "可选简介",
	PublishLocaleLabel:          "站点语言",
	PublishLocaleZH:             "中文 (zh)",
	PublishLocaleEN:             "English (en)",
	PublishThemeModeLabel:       "默认配色模式",
	PublishLightThemeLabel:      "浅色主题",
	PublishDarkThemeLabel:       "深色主题",
	PublishScopeLabel:           "发布范围",
	PublishScopeEntireVault:     "整个知识库",
	PublishHomeLabel:            "首页文档",
	PublishHomeAuto:             "自动选择",
	PublishExcludeTagsLabel:     "排除标签",
	PublishExcludeTagsHint:      "逗号分隔，命中节点及其子孙将被排除（如 private, draft）",
	PublishIncludePDFAnnLabel:   "包含 PDF 批注与评论",
	PublishOutputDirLabel:       "输出目录",
	PublishOutputDirPlaceholder: "留空时点「本机预览」将自动使用临时缓存目录",
	PublishOutputDirMissingFmt:  "输出目录不存在：%s",
	PublishSaveConfigBtn:        "保存配置",
	PublishBuildBtn:             "发布静态站点",
	PublishPreviewBtn:           "本机预览",
	PublishRebuildPreviewBtn:    "重新构建并预览",
	PublishOpenBrowserBtn:       "在浏览器中打开",
	PublishStopPreviewBtn:       "停止预览",
	PublishOpenDirBtn:           "打开输出目录",
	PublishPreviewRunningFmt:    "本机预览运行中：%s",
	PublishPreviewZeroConfigTip: "未指定输出目录时，将自动构建到 .vault/cache/site-preview/ 并启动本机预览。",
	PublishRunningLabel:         "正在构建静态站点…",
	PublishConfigSavedMsg:       "发布配置已保存",
	PublishResultTitle:          "发布结果",
	PublishStatsDocsFmt:         "文档数：%d",
	PublishStatsObjectsFmt:      "对象：%d",
	PublishStatsSizeFmt:         "总体积：%s",
	PublishStatsPDFJSYes:        "PDF.js：已包含",
	PublishStatsPDFJSNo:         "PDF.js：已跳过（无 PDF）",
	PublishWarningsFmt:          "查看告警（%d 条）",
	PublishForceTitle:           "目标目录非空",
	PublishForceDescFmt:         "目录「%s」非空且不包含 Guta 站点清单（.guta-site-manifest.json）。",
	PublishForcePreserveNote:    "确认继续后，Guta 仅覆写同名发布产物并写入清单，不会删除您原有的其他文件；您也可以取消并另选空目录。",
	PublishForceConfirmBtn:      "继续发布并保留既有文件",
	PublishForceChooseOtherBtn:  "另选空目录",
}

var enUSTexts = UITexts{
	Close:  "Close",
	Cancel: "Cancel",
	Browse: "Browse...",
	Delete: "Delete",
	Accept: "Accept",
	Reject: "Reject",
	Save:   "Save",
	Or:     "or",

	ToggleSidebar:       "Toggle Sidebar",
	ExpandSidebar:       "Expand Sidebar",
	Search:              "Quick Switcher / Search (⌘P)",
	NewNote:             "New Note",
	NewFolder:           "New Folder",
	NewDrawing:          "New Drawing",
	ImportEllipsis:      "Import...",
	ExportEllipsis:      "Export",
	SyncNow:             "Sync Now",
	Conflicts:           "Conflicts",
	Proposals:           "Proposals",
	Trash:               "Trash",
	AIChat:              "AI Assistant",
	VaultSettings:       "Settings",
	ExplorerTitle:       "Explorer",
	CollapseExpandAll:   "Collapse / Expand All",
	NodeActions:         "Node Actions",
	SwitchVault:         "Switch Vault",
	NoVaultShort:        "No vault",
	NoFolderOpen:        "No folder open",
	WelcomeSidebarTip:   "Open or create a local vault on the right",
	EmptyVault:          "Empty vault",
	NotePlaceholder:     "Note title...",
	FolderPlaceholder:   "Folder name...",
	CreateNote:          "Create Note",
	CreateFolder:        "Create Folder",
	CreateInRoot:        "Creates in vault root",
	CreateInFolderFmt:   "Creates in \"%s/\"",
	UntitledNote:        "Untitled",
	UntitledFolder:      "Untitled folder",
	UntitledDrawing:     "Untitled drawing",
	DocTitlePlaceholder: "Untitled",

	CtxNewNoteHere:     "New Note Here",
	CtxNewFolderHere:   "New Folder Here",
	CtxNewDrawingHere:  "New Drawing Here",
	CtxNewChildNote:    "New Child Note",
	CtxNewChildFolder:  "New Child Folder",
	CtxNewChildDrawing: "New Child Drawing",
	CtxRename:          "Rename",
	CtxNodeActions:     "Rename / Move / Sort...",
	CtxDelete:          "Move to Trash",

	NewTab:             "New Tab",
	ScrollTabsLeft:     "Scroll Tabs Left",
	ScrollTabsRight:    "Scroll Tabs Right",
	TabListMenu:        "Open Tabs",
	CloseOtherTabs:     "Close Other Tabs",
	CloseAllTabs:       "Close All",
	NoOpenTabs:         "No open tabs",
	ToggleView:         "Toggle View",
	ToggleAISidebar:    "Toggle AI Sidebar",
	CloseTabPrefix:     "Close ",
	NoFileOpen:         "No file is open",
	CreateNewNoteHint:  "Create new note (⌘T)",
	GoToFileHint:       "Go to file / Search (⌘P)",
	StatusShortcutHint: "⌘P Search · ⌘T New · ⌘S Save",
	Backlinks:          "Backlinks",
	DocMoreActions:     "Document Actions",
	ExportDoc:          "Export",
	ExportAnnotatedPDF: "Export Annotated PDF",
	MarkdownModeSource: "Source",
	MarkdownModeSplit:  "Split",
	MarkdownModeRead:   "Read",
	DocAiSubmenu:       "Whole-document AI",
	DocAiRewrite:       "Rewrite Document",
	DocAiPolish:        "Polish Document",
	DocAiExpand:        "Expand Document",
	DocAiShorten:       "Shorten Document",
	DocAiTone:          "Adjust Tone",
	DocAiFixGrammar:    "Fix Grammar",
	DocAiStructurize:   "Structurize Layout",
	DocAiDraft:         "Rewrite by Instruction",

	WelcomeTitle:      "Welcome to Guta",
	WelcomeSubtitle:   "Local-first knowledge base with rich-text editing",
	OpenFolderTitle:   "Open folder as vault",
	OpenFolderDesc:    "Choose an existing local folder as your Guta vault.",
	OpenBtn:           "Open...",
	CreateVaultTitle:  "Create new vault",
	CreateVaultDesc:   "Pick an empty folder to initialize a fresh vault.",
	CreateBtn:         "Create...",
	EnterPathManually: "Enter path manually",

	SyncNotConfigured: "Sync not configured",

	PaletteTitle:       "Quick Switcher",
	PalettePlaceholder: "Search note titles or content...",
	PaletteEmpty:       "No matching notes",

	SettingsTitle:         "Settings",
	SettingsNavVault:      "Vault",
	SettingsNavAI:         "AI",
	SettingsNavSync:       "WebDAV Sync",
	SettingsNavExport:     "Export & Typst",
	SettingsNavGC:         "Storage GC",
	SettingsNavAppearance: "Appearance",

	VaultSectionDesc:     "Manage multiple local vaults and switch quickly while keeping one active vault isolated for search, links, and sync.",
	VaultRecentTitle:     "Known vaults",
	VaultRecentEmpty:     "No recent vaults yet. Open or create one below.",
	VaultActiveBadge:     "Active",
	VaultSwitchBtn:       "Switch",
	VaultRemoveBtn:       "Remove",
	VaultOpenOtherBtn:    "Open another vault...",
	VaultCreateOtherBtn:  "Create new vault...",
	VaultManageBtn:       "Manage vaults...",
	VaultPathLabel:       "Enter vault path manually",
	VaultPathHint:        "/path/to/your/vault",
	CreateVaultBtn:       "Create Vault",
	SwitchVaultBtn:       "Switch Vault",
	WebDAVSectionTitle:   "WebDAV Sync",
	WebDAVURLLabel:       "WebDAV URL",
	WebDAVUserLabel:      "Username",
	WebDAVPasswordLabel:  "Password (stored in OS Keychain only)",
	WebDAVSaveBtn:        "Save & Bind",
	WebDAVConfirmBtn:     "Confirm Binding",
	SyncAllOfflineToggle: "Sync all offline copies",
	SyncAllOfflineHint:   "When on, large assets (>5MB by default) also download automatically in the background; when off they are fetched on demand when opening a node.",
	TypstSectionTitle:    "Typst PDF Export",
	TypstBinLabel:        "Typst binary path (empty = auto-detect)",
	TypstBinHint:         "Auto-detect PATH / Homebrew",
	TypstSaveBtn:         "Save Path",
	TypstProbeBtn:        "Probe Again",
	TypstDownloadBtn:     "Download Typst",
	GCSectionTitle:       "Unreferenced Asset Cleanup",
	GCSectionDesc:        "Removes only assets unreferenced in active/trash docs, proposals and conflicts past the safety window.",
	GCSafetyDaysLabel:    "Safety window (days)",
	GCSaveDaysBtn:        "Save Window",
	GCCleanupBtn:         "Clean Up Now",

	AppearanceSectionTitle: "Appearance & Language",
	LanguageLabel:          "Language",
	LanguageDesc:           "Switch the desktop UI language immediately.",
	LanguageZH:             "简体中文",
	LanguageEN:             "English",
	ThemeLabel:             "Theme mode",
	ThemeDesc:              "Choose Light, Dark, or follow system appearance.",
	ThemeSystem:            "System",
	ThemeLight:             "Light",
	ThemeDark:              "Dark",
	ThemeGalleryTitle:      "Themes",
	ThemeGalleryDesc:       "Applies immediately to the native shell, rich-text editor, Markdown, drawing board, and PDF viewer.",
	ThemeBuiltinBadge:      "Built-in",
	ThemeCustomBadge:       "Custom",
	ThemeActiveBadge:       "Active",
	ThemeLightPairBadge:    "Light Pair",
	ThemeDarkPairBadge:     "Dark Pair",
	ThemeSystemPairHintFmt: "System: Light \"%s\" · Dark \"%s\"",
	ThemeSetLightPair:      "Pair Light",
	ThemeSetDarkPair:       "Pair Dark",
	ThemeCustomSection:     "Custom Theme Extensions",
	ThemeCustomDesc:        "Place *.json theme files in the local themes folder or import directly. Omitted tokens inherit from the base light/dark theme.",
	ThemeImportBtn:         "Import JSON...",
	ThemeExportTplBtn:      "Export Template...",
	ThemeOpenDirBtn:        "Open Folder",
	ThemeReloadBtn:         "Reload",
	ThemeDeleteBtn:         "Delete",
	ThemeDirLabelFmt:       "Themes dir: %s",

	AITitle:             "AI Assistant",
	AINewChat:           "New Chat",
	AISettings:          "AI Settings",
	AIClose:             "Close AI",
	AINoProvider:        "No provider configured. Open Settings to add one.",
	AIDocChip:           "Current doc",
	AISelChip:           "Selection",
	AIAutoChip:          "Auto-apply",
	AIClearSel:          "Clear",
	AISelCountFmt:       "%d blocks",
	AIRoleUser:          "You",
	AIRoleAssistant:     "AI",
	AIStatusStreaming:   "Generating...",
	AIStatusAborted:     "Stopped",
	AIStatusError:       "Error",
	AIContextAttached:   "Doc context attached · v%d",
	AIToolShowDetails:   "Show details",
	AIToolHideDetails:   "Hide details",
	AIToolRunning:       "Running",
	AIToolSucceeded:     "Done",
	AIToolFailed:        "Failed",
	AIProposalPending:   "Pending proposal",
	AIProposalAccepted:  "Accepted",
	AIProposalRejected:  "Rejected",
	AIProposalOpenDiff:  "Review Diff",
	AIInputPlaceholder:  "Ask AI about your notes...",
	AIStop:              "Stop",
	AISend:              "Send",
	AIProviderTitle:     "AI Provider Settings",
	AIProviderDesc:      "Configure OpenAI-Compatible (incl. Ollama) or Anthropic providers. Keys live only in OS Keychain.",
	AIProviderName:      "Provider name",
	AIProviderType:      "Protocol",
	AIProviderBaseURL:   "Base URL (empty = default)",
	AIProviderModel:     "Model",
	AIProviderTemp:      "Temperature (0–2)",
	AIProviderMaxTokens: "Max tokens",
	AIProviderAPIKey:    "API Key (blank keeps existing key)",
	AIProviderSave:      "Save Provider",
	AIProviderNew:       "New Provider",
	AIProviderListTitle: "Configured providers",
	AIProviderAutoApply: "Auto-apply edits",
	AIProviderEdit:      "Edit",
	AIProviderUse:       "Use",
	AIProviderDelete:    "Delete",
	AIAutoApplyOn:       "ON",
	AIAutoApplyOff:      "OFF",
	AIProviderSavedMsg:  "Saved provider: %s",
	AIProviderActiveTag: "Active",

	ConflictsTitle:      "Sync Conflicts",
	ConflictsDesc:       "Remote copies are staged under .vault/conflicts; local files stay untouched.",
	OpenMerge:           "Open Merge",
	ProposalsTitle:      "Pending Proposals",
	ProposalsDesc:       "Agent edits are staged under .vault/proposals. Review block-by-block before applying.",
	Review:              "Review",
	NodeActionsTitle:    "Node Actions",
	NodeTitleLabel:      "Title",
	NodeParentLabel:     "Parent ID (empty = root)",
	NodeSortLabel:       "Sort order",
	Rename:              "Rename",
	Move:                "Move",
	SetSort:             "Set Sort",
	TrashTitle:               "Trash",
	TrashDesc:                "Deleted items remain recoverable for 30 days.",
	TrashBack:                "Back to Workspace",
	TrashSearchPlaceholder:   "Filter by name or original location...",
	TrashFilterAll:           "All",
	TrashFilterDoc:           "Docs",
	TrashFilterFolder:        "Folders",
	TrashFilterMarkdown:      "Markdown",
	TrashFilterDrawing:       "Drawings",
	TrashFilterFile:          "Files",
	TrashColName:             "Name",
	TrashColLocation:         "Original Location",
	TrashColDeletedAt:        "Deleted / Retention",
	TrashColActions:          "Actions",
	TrashRootLocation:        "Root",
	TrashParentDeletedTag:    "parent deleted",
	TrashExpiredTag:          "Expired",
	TrashRemainingDaysFmt:    "%d d left",
	TrashDeletedToday:        "Today",
	TrashDeletedDaysAgoFmt:   "%d d ago",
	TrashSelectedCountFmt:    "%d selected",
	TrashSelectAll:           "Select all visible",
	TrashSelectItemFmt:       "Select %s",
	TrashRestoreSelected:     "Restore Selected",
	TrashDeleteSelected:      "Delete Permanently",
	TrashClearSelection:      "Clear",
	TrashDeletePermanently:   "Delete",
	TrashEmptyState:          "Trash is empty",
	TrashEmptyStateDesc:      "Deleted notes, folders, and files appear here.",
	TrashNoMatch:             "No items match the current filter",
	TrashNoVault:             "Open or create a vault first",
	TrashItemCountFmt:        "%d items",
	TrashConfirmDeleteTitle:  "Delete Permanently",
	TrashConfirmEmptyTitle:   "Empty Trash",
	TrashConfirmExpiredTitle: "Purge Expired Items",
	TrashConfirmCountFmt:     "Permanently delete %d item(s):",
	TrashConfirmIrreversible: "This action cannot be undone.",
	TrashConfirmSyncWarn:     "WebDAV sync is configured; remote copies will also be deleted.",
	TrashConfirmOrphanFmt:    "Note: %d unselected deleted child item(s) belong to selected folder(s) and will attach to Root if restored later.",
	TrashConfirmBtn:          "Delete Permanently",
	TrashBatchRestoreTitle:   "Restore Options",
	TrashBatchRestoreDescFmt: "%d of %d selected item(s) have a deleted parent folder. Choose how to restore them:",
	TrashRestoreBtn:          "Restore",
	RestorePrefix:            "Restore ",
	EmptyTrash:               "Empty Trash",
	PurgeExpired:             "Purge Expired",
	ImportTitle:         "Offline Import",
	ImportDesc:          "Import files into the selected node (or vault root). Original format is preserved by default; enable the option below to convert to KDoc.",
	ImportBtn:           "Import",
	ImportConvertOption: "Import and convert to KDoc (.md / .docx only)",
	ExportTitle:          "Offline Export",
	ExportDesc:           "Export the selected document/folder (or active tab) to a file or directory.",
	ExportOutLabel:       "Output path",
	ExportFormatMD:       "Markdown (.md)",
	ExportFormatPDF:      "PDF (.pdf)",
	ExportFormatDOCX:     "Word (.docx)",
	ExportSaveTitleFmt:   "Export as %s",
	ExportFilterMD:       "Markdown",
	ExportFilterPDF:      "PDF",
	ExportFilterDOCX:     "Word Document",
	ExportFilterZIP:      "ZIP Archive",
	ExportNoTarget:       "Select a document or folder first",
	ExportUnsupportedDoc: "Only KDoc documents and folders can be exported here",
	RestoreTitle:        "Restore from Trash",
	RestoreAncestors:    "Restore Ancestors",
	RestoreToRoot:       "Attach to Root",
	KeepLocal:           "Keep Local (Push)",
	TakeRemote:          "Take Remote",
	SaveAsCopy:          "Save as Copy",
	AcceptRemoteDelete:  "Accept Remote Deletion",
	ConfirmMerge:        "Confirm Merge",
	ConflictMergeTitle:  "Conflict Merge",
	ProposalReviewTitle: "Proposal Review",
	AcceptProposal:      "Accept Proposal",

	FileCardFileName:        "Filename",
	FileCardMimeType:        "MIME type",
	FileCardSize:            "Size",
	FileCardSHA256:          "SHA-256",
	FileCardDocType:         "Document type",
	FileCardExtractedText:   "Extracted text summary",
	FileCardNoExtractedText: "No extracted text yet (background extraction pending or the file has no extractable text).",
	FileCardOpenBtn:         "Open in system app",
	FileCardWritebackBtn:    "Sync writeback to vault",
	FileCardReplaceBtn:      "Replace original file",
	FileCardExportBtn:       "Export original file",
	FileCardConvertBtn:      "Convert to KDoc",
	FileCardExternalChanged: "The external edit copy was saved. Sync it back to the vault:",
	ExternalEditChangedFmt:  "External edit detected: %s was saved and can be written back to the vault",

	PublishRibbonTooltip:        "Publish Static Site",
	PublishRibbonActiveTooltip:  "Publish Static Site (preview running)",
	PublishMenuItem:             "Publish as Static Site…",
	PublishCommandDesc:          "Export this vault as a read-only static site or launch a zero-config local preview",
	PublishDialogTitle:          "Publish Static Site",
	PublishDialogDesc:           "Export a self-contained read-only static website with tree navigation, links, offline search, and all built-in document types.",
	PublishTitleLabel:           "Site title",
	PublishTitlePlaceholder:     "Defaults to vault folder name",
	PublishSubtitleLabel:        "Subtitle",
	PublishSubtitlePlaceholder:  "Optional description",
	PublishLocaleLabel:          "Site language",
	PublishLocaleZH:             "中文 (zh)",
	PublishLocaleEN:             "English (en)",
	PublishThemeModeLabel:       "Default color mode",
	PublishLightThemeLabel:      "Light theme",
	PublishDarkThemeLabel:       "Dark theme",
	PublishScopeLabel:           "Publish scope",
	PublishScopeEntireVault:     "Entire vault",
	PublishHomeLabel:            "Home document",
	PublishHomeAuto:             "Automatic",
	PublishExcludeTagsLabel:     "Exclude tags",
	PublishExcludeTagsHint:      "Comma-separated; matching nodes and descendants are excluded (e.g. private, draft)",
	PublishIncludePDFAnnLabel:   "Include PDF annotations and comments",
	PublishOutputDirLabel:       "Output directory",
	PublishOutputDirPlaceholder: "Leave blank to preview from temporary cache directory",
	PublishOutputDirMissingFmt:  "Output directory does not exist: %s",
	PublishSaveConfigBtn:        "Save Config",
	PublishBuildBtn:             "Publish Static Site",
	PublishPreviewBtn:           "Local Preview",
	PublishRebuildPreviewBtn:    "Rebuild & Preview",
	PublishOpenBrowserBtn:       "Open in Browser",
	PublishStopPreviewBtn:       "Stop Preview",
	PublishOpenDirBtn:           "Open Output Folder",
	PublishPreviewRunningFmt:    "Local preview running: %s",
	PublishPreviewZeroConfigTip: "When output directory is empty, preview automatically builds into .vault/cache/site-preview/.",
	PublishRunningLabel:         "Building static site…",
	PublishConfigSavedMsg:       "Publish config saved",
	PublishResultTitle:          "Publish Result",
	PublishStatsDocsFmt:         "Documents: %d",
	PublishStatsObjectsFmt:      "Objects: %d",
	PublishStatsSizeFmt:         "Total size: %s",
	PublishStatsPDFJSYes:        "PDF.js: included",
	PublishStatsPDFJSNo:         "PDF.js: skipped (no PDF)",
	PublishWarningsFmt:          "Warnings (%d)",
	PublishForceTitle:           "Target Directory Is Not Empty",
	PublishForceDescFmt:         "Directory \"%s\" is not empty and does not contain a Guta site manifest (.guta-site-manifest.json).",
	PublishForcePreserveNote:    "If you continue, Guta will only overwrite matching published artifacts and update the manifest without deleting your existing files. You can also choose an empty folder instead.",
	PublishForceConfirmBtn:      "Continue and Keep Existing Files",
	PublishForceChooseOtherBtn:  "Choose Another Folder",
}

func textsForLocale(locale string) UITexts {
	if locale == LocaleEN {
		return enUSTexts
	}
	return zhCNTexts
}

// T returns the localized string table reactively bound to st.Locale.
func (st *ShellState) T() UITexts {
	return textsForLocale(st.Locale.Get())
}

// SetLocale updates the active UI language ("zh-CN" or "en-US") and pushes
// the change to the mounted Document Plugin host.
func (st *ShellState) SetLocale(locale string) {
	if locale != LocaleEN {
		locale = LocaleZH
	}
	cur := st.currentResolvedPreferences()
	cur.locale = locale
	st.publishPreferencesState(cur, true)
}

// SetThemeMode updates the active appearance mode ("system", "light", or
// "dark") and pushes the change to the mounted Document Plugin host.
func (st *ShellState) SetThemeMode(mode string) {
	switch mode {
	case ThemeModeLight, ThemeModeDark:
	default:
		mode = ThemeModeSystem
	}
	cur := st.currentResolvedPreferences()
	cur.mode = mode
	if mode == ThemeModeDark {
		cur.theme = cur.dark
	} else {
		cur.theme = cur.light
	}
	st.publishPreferencesState(cur, true)
}
