# ClipRec UI 设计记录

## 2026-12-01 · 已确认应用图标正式落地

复用 v9 批准 PNG（白色胶片、红色播放键与红色剪刀），没有重画设计。正式 Header PNG、托盘/窗口多尺寸 ICO 和 EXE 内嵌图标现已统一；WPF 按最大 PixelWidth 选帧。构建流程自动注入图标资源，离线解码及资源/PE 检查通过，未操作桌面或改 Pencil。当前产物及哈希见 tests/G2正式包发布记录.json 的 iconFollowup。

## 2026-12-01 · 静态原型与独立应用图标 v9

当前边界：用户明确要求只完善 Pencil 静态原型，暂不制作动效或交互预览，动效留待后续 HTML 还原阶段。此条覆盖早期记录中的动效预览计划。

- 四张现有页面保留，不新增动态演示页面；录制条和贴纸均以静态设计表示。
- 应用图标已根据用户选中的「白色胶片框＋红色播放键＋红色剪刀」主题，通过内置 imagegen 重新生成独立 PNG，非截图裁剪。当前使用 `design/assets/cliprec-app-icon-v9.png`，Pencil 组件仍为 `J5MROC`，两张剪辑页面同步使用该组件。
- 提醒贴纸已替换为浅蓝色粗轮廓、斜线纹理箭头，可编辑组件 `pXRr3`、录制画面实例 `B1YlW`。展示静态外观。
- 保留后续需求：贴纸逐笔画出，画完后默认停留 1 秒消失；当前不实现该行为。`design/motion-tokens.json` 仅为未确认草案，已标记延后，不能视为定稿参数。
- 未创建 HTML 动效预览，未修改客户端源码。
- 当前预览：`design/reviews/20261201-static-v9/`。

### 独立图标生成记录

方式：内置 `image_gen`，生成后保存至项目资产目录，原生成文件保留。最终为黑底方形 PNG。

最终提示词：

> Create one NEW standalone software application icon, square, on a completely uniform solid near-black #080A0D background. The mark is a clean bold WHITE filmstrip rectangle with eight uniform BLACK rounded-rectangle sprocket holes (four down each side), a BLACK central video viewport with a vivid RED right-pointing play triangle, and a pair of bold RED scissors overlapping the filmstrip's lower-right corner. Two clean black circular holes in the red scissor handles. The play triangle must remain fully visible. Like a refined flat vector app icon, absolutely smooth solid clean edges, uniform substantial strokes, no texture, no grain, no speckles, no shadows, no glow, no gradients, no transparency, no 3D. Clear black negative space in every hole. Film frame in upper-left, scissors extending toward lower-right, one balanced compact composition with even padding. Only this single icon and black background. No text, no screenshot, no icon grid, no extra panels or symbols.

## 2026-12-01 · 一秒临时标注 v7

状态：已在当前录制界面绘制临时标注按钮及箭头贴纸出现状态，待评审；未实现客户端功能或可操作动效预览。

- 用户要求：除鼠标、手掌外，增加提醒用的标注贴纸，稍微动一下，默认约停留 1 秒。
- 本版交互方案：点工具条中的「临时标注」，再在录制画面中点一下放置箭头。放置后恢复原来的指针样式，箭头轻动一次，从出现到消失共 1 秒。
- 本次以箭头作为内置提醒贴纸，不增加设置页、下拉选择或多轨道；贴纸用于录制画面中的提醒，工具条自身仍不作为录制内容。
- 重复放置时替换上一个贴纸并重新计时，不累积多个标注。触发方式和单次放置后的返回行为是本轮设计方案，尚待实际操作评审。
- 录制工具条扩展为 354 × 56。新按钮 `rlfH1`、贴纸容器 `B1YlW` 位于既有 `i3vRG` 画面；图标和贴纸均为 Pencil 可编辑节点。
- 动效参数唯一维护在 `design/motion-tokens.json` 的 `temporaryAnnotation`：前 220 ms 完成一次轻微位移/缩放并稳定，850 ms 开始淡出，1000 ms 移除。减少动效时仅保留显隐。
- 已实际查看 Pencil 工具条和画面渲染；当前箭头是出现时刻的静态示意，尚未验证实时动画、点击放置或实际录制效果。
- v7 预览位于 `design/reviews/20261201-annotation-v7/`。

## 2026-12-01 · 轻量录制工具条 v6

状态：已依用户最新反馈更新 Pencil，完成当前保留画面的静态自查；待整体评审，尚未修改客户端。

### 用户已明确的交互

- 快捷键唤起并完成框选后，仅提供「开始录制」「取消」，不提供「重新框选」。需要调整时可拖动选区边框，取消后可重新唤起框选。
- 取消准备状态下的拖动六点图标和「工具条可拖动，录制范围保持不变」说明文字；不增加装饰性提示。
- 录制条仅显示计时、内置鼠标、内置手掌和停止。两种指针样式平铺，点击立即切换，当前样式高亮。
- 鼠标样式不放入设置页，也不使用下拉或弹出选择面板。用户最后明确只需要内置样式；自定义图片、JPEG/PNG 选择入口不进入本版。
- 设置窗口只保留已有导出设置，不新增鼠标配置。
- 用户明确确认：按住空格时，放大鼠标附近的视频画面；松开后恢复原始画面。放大的对象是视频内容，不是鼠标贴图。
- 工具条不放「Space / 放大」控件，下方只留「按住空格放大画面，松开恢复」小字。缩放比例及动态体验仍待后续验证，当前不作为定稿参数。

### 画面与图标

- 当前 Pencil 文件仍为 `D:\pen\任务\录制剪辑.pen`。
- 保留四张页面：`i8QLXz` 主界面、`e5dAFk` 导出设置、`Q5tYAa`（03 框选完成 · 开始或取消）、`i3vRG`（04 正在录制 · 悬浮工具条）。当前画布已移除独立的 05 / 06 状态，不重建它们。
- 准备工具条为 264 × 56，录制工具条为 306 × 56；按钮高度均为 40，统一圆角和间距。
- 应用标志由剪刀改为蓝底白色录制符号，使用 Material Symbols Outlined 的 `screen_record`。Pencil 可复用组件为 `J5MROC`，已同步至两张编辑器画面。
- 合并图标由纵向汇合箭头改为 Lucide `fold-horizontal`（左右合拢），提示含义为「合并相邻片段」。用户已指定的 `][` 分割符号继续保留。
- 图标调研参考 [CapCut 官方拼接说明](https://www.capcut.com/resource/stitch-videos)：其桌面教程采用「Create compound clip」命令。该命令仅作为功能含义参考，本项目没有把 Lucide 图标称作剪映专有图标。

### 检查与交付

- 已通过 Pencil 渲染查看两种录制状态和工具条细节，确认没有多余拖动手柄、重新框选、下拉框或放大按钮。
- 两张录制页面的裁剪容器边界检查均无越界；准备状态无说明文字，录制状态仅保留空格提示。
- 静态稿中的鼠标选择和空格提示不代表客户端行为已经实现；尚未执行实际录制、键盘输入冲突、缩放画质或导出验证。
- 当前预览位于 `design/reviews/20261201-recording-v6/`，包含四张页面和应用图标。

## 2026-12-01 · 单时间线与分割符号 v4

状态：已按用户连续反馈修改两张 Pencil 画面，完成静态渲染与边界自查，待整体评审；客户端尚未实施。分割图标采用用户本轮明确指定的 `][` 样式。

### 已明确的产品定位

- 仅一条视频时间线，像截图工具一样快速截取视频，简单修剪后复制或保存。
- 保持轻量，不引入多轨道管理、轨道增删或其他复杂剪辑流程。
- 继续使用原 Pencil 文件及两个顶层节点：`i8QLXz`（主界面）、`e5dAFk`（中央设置弹窗）。本版覆盖 v1 的对应界面，历史记录仅供追溯。

### 本版修改

- 移除时间轴右侧的缩放滑块、加减号及适应/全屏样式按钮；预览区保留播放控制。
- 工具栏移除「剪辑工具」标题和文字标签，仅保留撤销、重做、分割、删除、画面裁剪、合并六个图标。
- 移除含义不清的扫描框「时间裁剪」按钮；调整时长直接拖动片段两端手柄。
- 分割采用用户手绘参考的 `][` 左右切开符号，以原生矢量路径绘制，节点为 `mH0Ub`、`ly32K`；不是截图或位图。此符号也可见于 [Shotcut 官方时间线说明](https://forum.shotcut.org/pub/about-the-timeline) 的 Split 操作。
- 其他剪辑工具采用 Material Symbols Outlined：`undo`、`redo`、`delete`、`crop`、`merge_type`。合并由链条图标改为汇合箭头。
- 取消「轨道 1」标签，左侧控制区缩窄为 48 px，仅显示原声喇叭按钮；一条时间线仍可包含多个先后排列的片段。
- 喇叭按钮表示原声开关：当前展示原声开启，关闭状态使用 `volume-x`；含义为当前视频原声的开关，不增加音轨。实际点击和导出处理尚未实现。
- 顶部主要按钮文案为「复制视频」「保存视频」，设置继续通过中央弹窗呈现。

### 检查与交付

- 两张稿均已核对：移除项为 0，每张具有 1 个 `][` 原生矢量图标和 1 个原声开关，裁剪容器未发现越界。
- 已实际查看工具栏、主界面及弹窗状态渲染，图标、间距和单条时间线布局正常。
- 最新预览：`design/reviews/20261201-settings-v4/i8QLXz.png`、`design/reviews/20261201-settings-v4/e5dAFk.png`。
- 仍停留在 Pencil 静态设计评审；未修改正式客户端，也未执行客户端交互或录制验证。

## 2026-12-01 · 设置中央弹窗 v1

状态：已绘制并完成静态视觉自查，待用户评审；尚未定稿或实施。

### 本轮范围

- 用户提供现有 ClipRec 界面及导出设置参考，要求先画入当前 Pencil 文件。
- 沿用深色剪辑器、蓝色主要操作、视频预览和底部时间轴。
- 默认主界面使用完整宽度展示视频和剪辑工具；设置由右上角「设置」进入，以中央模态弹窗呈现。
- 本轮为 L1 局部设计，交付主界面和弹窗打开两种静态状态；未修改业务源码。

### 设计位置

- Pencil 文件：`D:\pen\任务\录制剪辑.pen`，沿用用户当前打开的文件。
- `01 主界面 · 设置关闭`：顶层节点 `i8QLXz`，1360 × 860。
- `02 设置打开 · 中央弹窗`：顶层节点 `e5dAFk`，1360 × 860。
- `导出设置 · 居中对话框`：节点 `u4sv3n`，600 × 476；位于主窗口内容区中央。
- 参考素材：`design/assets/cliprec-reference-editor-20261201.png`，来自用户附件；仅视频预览与片段缩略图使用图片，主界面和设置控件均为可编辑图层。

### 本版交互约定（供评审）

- 点击右上角「设置」打开中央弹窗，主界面增加暗色遮罩。
- 弹窗包含保存位置、打开目录、画质分辨率、导出帧率、视频格式、导出范围和导出后打开目录选项。
- 「保存设置」应用修改并关闭；「取消」、关闭按钮或 Esc 放弃本次修改后关闭。
- 打开时焦点进入弹窗，弹窗内约束键盘焦点；关闭后焦点返回「设置」。
- 点击、键盘和实际保存行为尚未制作可操作预览或接入客户端；当前 Pencil 表示上述静态状态。

### 本轮自查

- 已使用 Pencil 实际渲染截图检查两个完整画面及弹窗细节，核对对齐、内容和遮罩层级。
- 已检查裁剪容器内的直接子节点边界，未发现溢出。
- 主要蓝色按钮白字对比度约 4.56:1；表单正文约 10.67:1，标签约 7.87:1。
- 设计稿外部素材使用相对于 Pencil 文件的项目内路径，避免依赖临时附件位置。
- 本轮按用户「先画到 Pencil」的要求停在设计评审；尚未运行客户端端到端验证，也未将本版视为已确认设计。
