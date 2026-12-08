# Bryfo 设计规范

更新：2026-12-08

## 方向
高密度、边界克制的多邮箱智能工作台：以三栏可拖拽邮件工作区为核心，常态用明度面块与留白分层，把高对比描边与实心主色严格留给当前焦点、真实边界和主操作。

## 品牌资产（不动）
- 应用标识与图标：`web/public/icon.svg` 与 `web/public/apple-touch-icon.png` 保持不变（用户确认）
- 主题皮肤体系：保留 `web/src/lib/theme.tsx` 与 `web/public/theme-init.js` 定义的 5 套皮肤（`contrast` 默认、`default`、`glass`、`mouve`、`brutalism`）及亮/暗/系统三态无闪烁初始化（用户确认）
- 品牌字体栈：正文使用 `--font-sans`（Geist Variable + PingFang SC / Noto Sans SC），代码、指纹与定量元信息使用 `--font-mono`（Geist Mono Variable）（用户确认）

## 语义角色
变量在 `web/src/styles/index.css`，这里只写每个角色用在哪，不抄取值。
- `--background` 与 `--surface`：工作台底层画布用 `--background`，阅读窗格、卡片与抽屉主平面用 `--surface`，次级信息条与折叠旧信用 `--surface-secondary`（Agent 推断）
- `--foreground` 与 `--muted`：主标题、未读主题与正文用 `--foreground`；已读摘要、时间戳、分组小标题与占位符用 `--muted`，所有皮肤下小于 14px 文字对比度不低于 4.5:1（用户确认）
- `--accent` 与 `--accent-foreground`：只用于主操作按钮（写信、发送、回复）、当前会话左侧 `3px` 竖条与激活底板、AI 入口图标，不用作普通状态胶囊实心底色（用户确认）
- `--warning`、`--danger`、`--success`：`--warning` 只用于逾期未回、待审拦截与追踪像素告警；延后与排期提醒一律用中性次级样式；`--danger` 只用于删除、退回与验签失败；`--success` 只用于验签通过与完成态（用户确认）
- `--border`、`--field-border`、`--focus`：输入框用 `--field-border` 与 `--field-background`；所有可聚焦控件保留 `--focus` 键盘可见轮廓（Agent 推断）
- 字体：全站最小字号 `11px`（徽标、快捷键、体积与时间），禁用 `10px` 及以下字号；列表未读主题 `13px` 半粗体，已读主题 `13px` 常规前景色，摘要 `12px` `--muted`，所有计数与时间加 `tabular-nums`（用户确认）
- 形状：高对比皮肤（`contrast`）下实心与次级按钮、输入框、浮层保持 `--border-width` 清晰描边，但 `.button--ghost` 纯图标与轻量文字按钮常态透明无框，`.surface--secondary` 次级面块采用 `1px` 弱化描边与明度分层避免多层粗框套叠（用户确认）
- 动效：高频导航切换（侧栏账号、文件夹、标签）只用 GPU 合成层 `translate3d`（`.bryfo-nav-active-pill`）与 CSS 宽度过渡，不在高频列表上使用跨节点布局动画；正文编辑器最小高度通过 `--tiptap-min-h` 按内联回复或独立抽屉分别注入（Agent 推断）

## 可用组件
- 组件与图标体系：`@heroui/react` v3 + `@heroui/styles` v3 + `@gravity-ui/icons`，切换类复合组件必须保留 `<Switch.Content>`、`<Checkbox.Content>`、`<Radio.Content>` 交互包裹层；弹层与抽屉遮罩统一使用 `variant="opaque"`。
- `web/src/components/SenderAvatar.tsx` 与 `web/src/lib/utils.ts`：统一发件人头像，BIMI 缺失时回退为清洗括号附注与连接符后的双字中文或双字母缩写。
- `web/src/components/OTPButton.tsx`：列表行内验证码复制胶囊，采用次级高对比描边样式并与元数据同行排布，垃圾箱与回收站禁用。
- `web/src/components/AddressChipInput.tsx`：收件人/抄送/密送地址芯片输入，紧凑邮件表单统一开启 `inlineLabel` 单行横向对齐。
- `web/src/components/RichEditor.tsx`：富文本邮件编辑器，工具栏宽度拉满 `100%` 并闭合底边分割线。
- `web/src/components/ui/MarkdownContent.tsx`：所有 AI 总结、智能问答与流式回复的统一 Markdown 渲染出口。
- `.bryfo-nav-active-pill`、`.tabs__indicator` 与 `.bryfo-label-tag`（定义于 `web/src/styles/index.css`）：跨 5 套皮肤均清晰可见的侧栏/分段激活底板、Tabs 指示器与对比度达标的自定义标签样式。

## 样板页面
- `web/src/components/ThreadList.tsx`：邮件列表、按需展开检索区、跨皮肤选中行、单行标签上限与账号短前缀已完全按本规范完成。
- `web/src/components/ThreadView.tsx`：阅读窗格容器自适应单行顶栏、已读历史消息默认折叠、暗色透明沙箱正文与紧凑内联回复已完全按本规范完成。
- `web/src/components/Sidebar.tsx`：双模全局侧边栏跨皮肤激活底板与精简三层底栏已完全按本规范完成。
- `web/src/components/ComposeModal.tsx`：独立写信抽屉横向信封表单与底部工具栏已完全按本规范完成。
- `web/src/components/AISidebar.tsx`：AI 邮件助手侧栏轻量气泡与输入区已完全按本规范完成。
- `web/src/components/FeedView.tsx`：订阅阅读流无框短前缀账号标识、暗色透明沙箱正文与单层卡片边界已完全按本规范完成。
- `web/src/components/SettingsModal.tsx`：多面板设置弹窗跨皮肤激活导航与各子面板次级面块降噪已完全按本规范完成。
- `web/src/features/account/AccountRoutes.tsx`：个人中心与账单工作台导航激活态、皮肤切换器、设备/MCP 面板与隐私数据面板层级已完全按本规范完成。
- `web/src/features/admin/AdminLayout.tsx`：管理后台导航外壳、概览指标卡与各管理子页 `11px` 字号下限已完全按本规范完成。
- `web/src/components/AuthPage.tsx`、`web/src/components/OnboardingCard.tsx` 与 `web/src/components/AddAccountModal.tsx`：登录注册页跨皮肤 Tabs 与紧凑顶栏、首次引导清单单层分割及添加邮箱弹窗模式切换与表单对齐已完全按本规范完成。
- `web/src/features/legal/PrivacyPage.tsx` 与 `web/src/features/legal/TermsPage.tsx`：隐私说明与服务条款页紧凑顶栏、无框明度矩阵与去卡片化长文分隔排版已完全按本规范完成。

## 用户取舍
- 2026-12-08：高对比皮肤下 `.button--ghost` 纯图标按钮常态不加粗黑实线框，选中会话行用左侧 `3px` 主色竖条加浅主色底区分（用户确认）
- 2026-12-08：阅读窗格桌面顶栏保持单行并按职责分组，低频工具收入「更多」；当内联回复展开时自动收起上方 AI 预拟草稿卡并滚入完整编辑与发送栏（用户确认）
- 2026-12-08：多封往来会话默认将较早且已读的历史消息折叠为单行摘要条，未读消息与最新一封保持展开，并在标题下方提供一键展开/折叠开关（用户确认）
- 2026-12-08：「语义搜索」内聚入搜索框尾部，快捷筛选胶囊仅在搜索聚焦或输入非空时展开；收件箱行不重复展示默认分类胶囊，自定义标签单行最多展示 2 个（超出收为 `+N`）（用户确认）
- 2026-12-08：多邮箱聚合列表采用「6px 账号色点 + 去域名短前缀」置于首行右侧时间旁，悬浮展示完整邮箱，不为单账号胶囊单独撑起第四行边框（用户确认）
- 2026-12-08：写信抽屉、内联回复与 AI 助手统一采用单行前缀标签紧凑表单与降噪边框，并在全部 5 套皮肤亮/暗模式下保持一致可读性（用户确认）

## 不要做
- 不要在移动端（`< 768px`，`390px` 基准）顶栏或底栏并排堆叠超过 3 个无文字纯图标按钮，也不要让相邻按钮使用相同图标（Agent 推断）
- 不要让 HeroUI `<Select>` 在水平工具栏或紧凑行内继承默认 `100%` 宽度撑破单行布局，紧凑行内选择器需显式约束为自适应宽度并加单行省略（Agent 推断）
- 不要在阅读窗格顶栏使用只看视口宽度的断点控制按钮显隐，必须基于阅读区 `@container` 容器实际宽度优雅折叠，防止打开 AI 侧栏四栏并排时按钮重叠（Agent 推断）
- 不要在暗色自适应模式下遗漏沙箱邮件 `<iframe>` 的 `color-scheme` 同步，防止浏览器强制绘制纯白底色导致浅色正文失读（Agent 推断）
- 不要在列表行内把验证码胶囊或「已延后」标签画成实心主按钮或告警黄底，避免多行同时抢占视觉焦点（用户确认）
