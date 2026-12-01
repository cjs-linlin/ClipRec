# Pencil → XAML 参数映射与验证（G2 UI v2）

2026-12-01；分支 feat/g2-editor-ui。本轮只修改 EditorLayout.xaml、NativeEditor.ps1。core.go、windows_windows.go、EditorSettings.ps1、EditorBehavior.ps1 均保持本轮开始时 SHA256 不变。

## 原型证据

通过 Pencil MCP 直接读取 D:\pen\任务\录制剪辑.pen 的 i8QLXz、e5dAFk：Get 结构、resolveVariables 后的精确属性、includePathGeometry。没有解析 .pen 文件，没有用截图目测参数，没有修改设计稿。

| 节点 | Pencil 参数 | 实现映射 |
| --- | --- | --- |
| i8QLXz | 1360×860，背景 #131416，圆角12 | Window 不透明、Opacity=1、无玻璃；根布局同基准尺寸 |
| ujxpn / jhGi9 / i7IQh | 标题28、操作栏64、状态28 | 28/64/*/228/28 根行高；原生可调整大小的深色自绘标题栏 |
| m2TwH | padding 8,20,0,20；gap16 | 预览卡 Margin=20,8,20,16；时间线左右20 |
| ZQTiE | 1320×488；圆角8；#0D0E10；边 #2E3239/1 | PreviewCard 同值；内部舞台/进度/播控同卡片 |
| tqWSc / wX2sX / DDZlI | 舞台412、进度14、播控62；播控padding左右18、gap12 | 固定14/62行、舞台占余量；按钮32×36 |
| x1D2E / h5h6kA | 视频700×396；中央60×60、圆角30、RGBA #111318B0 | 同尺寸视频容器；WPF ARGB #B0111318；加载与圆形播放键互斥 |
| RCmXv | 66×32；padding左右10；字号13；箭头13 | SpeedCombo 专用模板，1.0x；不沿用42高表单模板 |
| d7xy9 | 高228；圆角8；#1B1D21；边 #343840 | 工具52、标尺36、轨道124、底16 |
| P6RkSD | #1C1E22；长刻度13/短7；字号11 | 自适应有界间隔；标尺与片段共用时间坐标，长视频不枚举每秒 |
| Vxl7A / v1vZI | 轨道 #16181B；左栏48×124、#1D2025 | 实际轨道绘制宽=1320-56-20=1244；首绘绑定视口宽度 |
| TnzFs / j89wS | 高92；圆角5；普通 #57292E/边#98636A；选中#6C2E35/边#E1A0A5 1.5 | 片段间隙4，坐标统一；窄片段收起缩略图，文字避让一致 |
| Un1zG / zmmjA / d5USy | 缩略98×52，位置8,8；文字119,11和119,32；字号12/10 | 文件名/时长双行；波形位于65—87范围 |
| QFVNq / Hmeb6 / tpvVu | 红线1.5×160 #EC777E；标签56×24 #A7444B 圆4；指针12×8 | 独立 PlayheadLayer，动态时间胶囊及原生三角路径 |
| v8W83 / u4sv3n | 遮罩从y28开始、RGBA#00000080；弹窗600×476；圆12；边#4A4F58 | 遮罩跳过标题栏；弹窗全局位置380,206；阴影blur48/depth16/opacity.44 |
| AFKO2 / ARdYi / Dzqk9 | 76/324/76；表单左右及下padding28、gap22 | 固定三层；双列262/20/262；字段高42、圆6 |
| P8EGi / twWKT | 目录44×42；范围262×42、#1C1F24、边#494F59、padding4/gap2 | 矢量 folder；有统一外框的126×34分段项 |
| KMxD3 | 18×18；圆4；#2475D7；check13 | CheckBox 自定义矢量模板，无字符勾选 |
| bM3OE / XDX00 | 72×38 / 98×38；gap10；右padding28 | 同尺寸操作按钮 |
| 字体 | Noto Sans SC；时间 JetBrains Mono；目录 Inter | 本机已安装 Noto Sans SC；时间与目录分别声明原字体并提供 Consolas/Segoe UI 回退，不将字体回退宣称为逐字形一致 |

## 图标来源

自定义分割路径直接来自 mH0Ub：`M3 3h6v18h-6m18-18h-6v18h6`，viewBox 24×24，描边2。
其他 Pencil icon 节点保存的是 library/name，未嵌入原生 path；按对应名称使用官方标准 SVG 转换成 XAML Path/GeometryDrawing，没有使用字体符号。

- Lucide：[官方图标目录](https://github.com/lucide-icons/lucide/tree/main/icons)，包括 settings-2、copy、folder、volume-2、volume-x、play/pause、check 等。
- fold-horizontal：[原名称官方路径](https://github.com/lucide-icons/lucide/blob/0.468.0/icons/fold-horizontal.svg)。
- Material Outlined：[官方源目录](https://github.com/google/material-design-icons/tree/master/src)，用于 undo/redo/delete/crop 标准矢量。

## 验证结论

- 47 项 Pencil 数值断言通过：卡片尺寸、内部行高、倍速字号/宽高、轨道宽度、工具按钮、红色时间胶囊、弹窗尺寸/位置、表单控件、窗口不透明及加载状态互斥。
- 6 个时间/绘制坐标往返、12小时素材刻度节点上限、121—160宽片段文字与缩略图避让测试通过。
- 八套 PowerShell 无窗口回归通过；最终 XAML 接线检查78个控件，没有创建本机窗口句柄或启动媒体进程。
- 本轮 Go/ffprobe 八个媒体顶层用例及五个原声子场景通过。
- 独立静态审查提出的坐标差异、超长刻度、窄片段重叠三项均已修正并只读复核闭合。
- 未启动手测包，未查看截图进行目测，没有桌面自动化。真实窗口呈现、焦点、全屏、媒体及剪贴板仍待用户用 v2 手动复测。
