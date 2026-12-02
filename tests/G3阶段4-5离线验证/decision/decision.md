# G3 阶段4/5独立裁决

- 角色：新上下文独立裁决 Agent `/root/zoom_arbiter`；2026-12-01。
- 基线：正式项目根 AGENTS、README、需求台账 inc-20261201-v5、development-plan；当前分支有阶段1—3累计未提交修改，未改动或整理这些文件。
- 新授权以本次主控任务为准：用户已授权按阶段4离线通过后再阶段5实施；正式包不替换，不提交/合并/push，不接管桌面。
- 只写本目录分析证据；未实施正式代码。接口字段采用分析 A 已传主控的 `time/x/y`、`Origin/End/coeff` 和 Width/Height/Raster 命名，不要求开发中重命名。

## 结论与实施顺序

选 A 的完整归一化仿射状态与预编译 phases，结合 B 的生产链校准及显式尺寸 FFmpeg 方案。拒绝 B 在退出未归一时继续沿用旧锚点的建议，它会改变“每次新按下采当前鼠标点”的用户语义。

阶段4可依此实施；阶段5仍有已证的原公式阻断，必须用修正公式重新通过合成编码证据。现有 FFmpeg exit=0 不足以证明效果正确。实际 GUI、混合 DPI、F2/G1共存与真实录屏仍需用户手测，不得写成已验证。

允许分成三个互不重叠 owner：A 负责纯 Go Spec/Event/Program/Compile/Evaluate/LoadSidecar/存储；B 负责录制生命周期、共用输入、生产首PTS采集和有界 stderr；主控负责 WPF/C#、导出集成。正式文件只能有一位 owner。

## 独立核对证据

1. `recording_input_windows.go` 已能识别 F2 且在 down 采 GetPhysicalCursorPos，坐标仅归一化一次。`recording_clicks_windows.go` 当前 mouseOnly=true；当前 activeRecordingObserver 为单实例。应将 F2 接到该观察器的唯一消费循环，不能开第二观察器或为同一个 channel 开两个竞争 reader。
2. `recording_clock.go` 保留原始整数 PTS，按输入 tick 延迟校正单调时间，墙钟漂移大于5ms失效。其注释明确目前是“无滤镜、无B帧、无fps转换”的诊断前提，不能未经核对照搬到生产。
3. `windows_windows.go` 的 startCapture 当前没有生产 debug_ts 校准，stderr 直接到文件；录制参数没有显式诊断中的 -bf 0/-fps_mode passthrough。应以生产等价合成命令证明首 input→encoder0→首输出帧关系。不得改音频时间戳或加 copyts 来迁就效果。
4. `core.go:217` 的 runExport 当前先 trim/setpts/变速、concat，再做静态 crop。动态放大必须插在原片时间仍存在的位置；不能在 joined 编辑时间上直接使用原片事件。
5. `NativeEditor.ps1:668` 的 Refresh-CropPreview 会直接覆盖 Media.RenderTransform；若新增 zoom 也分别赋同一属性，两效果互相清除。需要统一组合函数或分层容器。
6. A 目录无完整文字分析文件；独立读到了 scale_probe.py、filter和结果。400×240/60fps 进入+退出，旧上下文尺寸公式丢标记41/90帧；显式尺寸保留90帧，x/y各方向范围约1.06/1.07px。范围并非径向最大漂移，不能混作同一指标。
7. B 的 encoded-report.json/probe脚本可追溯：640×360/60fps、libx264/yuv420p/CRF0，旧 crop=(iw-ow)*anchor 漂移158.949px且20/30帧标记丢失，exit仍为0；显式尺寸+exact=0为1.4615px，显式尺寸+exact=1为0.5701px。该结果只覆盖一个锚点、进入段和CRF0。
8. 本裁决新增 geometry-check.py / geometry-report.json，仅做数学算术独立验证，未运行桌面。快速重按新目标与当前矩阵C0连续；5组尺寸的离散密集采样中 floor 径向误差约1.40px，最近整数约0.7001px。

## 连续性、状态机与共用接口

逻辑变换使用归一化源坐标：`q = s*p + (tx,ty)`。identity为(1,0,0)；新按点(a,b)目标为(1.5,-0.5a,-0.5b)。每次有效 down：在该事件原片时间求旧程序的当前矩阵 M0，截断旧 phase，从 M0 用250ms smoothstep过渡到本次新目标。up同理从当前矩阵回identity。

对任一标量 p，从p0到p1，D=.25秒，局部时间 d=t-Origin，系数为 `[p0,0,3*(p1-p0)/D²,-2*(p1-p0)/D³]`；Horner求值。被新事件提前截断时保留原 Origin 和系数，仅改有效 End，不能把多项式重新当作从0起算。持有/空闲段为常量phase。Go负责编译，C#/FF仅消费同一组系数和边界，不再各写ease-in/out。

- phase按 `[start,end)` 查找，边界由新phase取值；两端值需一致。字段保持 A 已发接口。
- 同时间事件采用原始Sequence稳定次序，不能用浮点排序改变 down/up 顺序。t之前无事件返回identity；超出有效媒体范围拒绝或按明确边界处理，不外推三次多项式。
- 已held时的键盘自动重复down忽略，不重采、不延长进场。up才退出held；下一次有效down必须重新采点。
- 有效down在区域外、工具条/不可用位置或缺点时不启动。此轮invalid down须与自己的up配对，不能用后续自动重复偷偷启动。
- 忽略孤立up；正常录制停止截断程序至实际视频末尾，不能倒推250ms强行加淡出。停在hold时视频可在放大态结束。
- 队列溢出、epoch断裂、缺native时钟证据或输入线程非正常退出时，不猜测缺失up。当前实现无法证明完整性就禁用本片zoom并给原因；继续保存视频和其他录制功能。
- 快速重按的口径是“从当时画面连续转向本次新锚点目标”。它只保证矩阵值C0连续；smoothstep重启不保证速度C1连续。不得声称转向段的新源点始终逐像素固定，也不得因此沿用旧点。

共用接口职责：`Compile`输入合法事件+Spec快照+媒体时域，产出不可变Program；`Evaluate`只查phase/Horner；`LoadSidecar(videoPath)`返回missing/ready/disabled及中文原因；`Raster`由明确版本指定几何量化，WPF和FF都消费它；存储只由Go owner负责。通过现有EXE纯数据命令输出Program亦可，但必须在newApp/UI初始化前处理。

Spec快照必须包含1.5、入/退各.25、easing/retarget算法版本、时间域定义、Raster规则与其epsilon；不允许用户换新版常量后旧视频改变效果。源数据 time/x/y 和三轴coeff必须finite、时序/维度/边界有效，不能只看JSON能解析。

## Raster及小于1像素的准确含义

固定源画布W×H；逻辑s>=1，`e=s-1`。e小于统一epsilon时明确走identity分支，避免0/0。否则有效锚点 `a=-tx/e,b=-ty/e`。凸插值保证a/b位于有效范围；只允许消除浮点末位误差，明显越界须验证失败。

推荐 Raster：`Ws=2*ceil(W*s/2)`、`Hs=2*ceil(H*s/2)`，`ox=floor((Ws-W)*a+.5)`、`oy=floor((Hs-H)*b+.5)`，再约束在[0,Ws-W]/[0,Hs-H]。WPF使用`Sx=Ws/W,Sy=Hs/H,translation=(-ox,-oy)`，不能继续使用同一个s作双轴比例。FF crop表达式显式复用同一Program导出的Ws/Hs表达式，不依赖动态scale后的iw/ih。

不要把量化后的Ws/Hs与未调整的 `ox=-W*tx` 混用，它不能保持有效锚点。仅floor偏移的每轴误差<1、径向可接近√2；本目录反例为(.99,.99)→1.40007px。最近整数偏移的每轴≤.5、径向≤√.5=0.707107px，是几何上相对理想有效锚点的界限。

上述是几何误差证明，不是编码像素质心保证。FF解码取样、4:2:0色度、缩放核、CRF22会带来额外误差；B的0.5701px也不是对新nearest规则的全面验证。阶段5必须新增多锚点/进入退出/快速重按的实际编码检测。Raster会产生整数像素量化阶跃；“矩阵连续”只指逻辑affine，不得称输出像素数学连续。

推荐滤镜骨架：`scale=Ws:Hs:eval=frame,crop=W:H:ox:oy:exact=1,setsar=1`。exact=1避免4:2:0按更小单位回退offset；setsar=1固定源画布输出的方像素。官方文档支持这些参数语义，但本机动态尺寸上下文问题以A/B实测为准，不能仅凭文档推翻。

## 时间域、剪辑、静态裁剪组合

Program的time与原片presentation时间绑定。WPF应从当前源时间求值，不能从墙钟/渲染帧数或编辑后拼接时间累计。存在非零首视频PTS时必须声明 MediaElement.Position 与源PTS的换算，在导出同样换算；不能一侧减firstPTS、一侧不减。

每个保留片段的顺序：`trim(start,end)`（仍保留原片PTS）→按原片t求zoom→固定W×H视口crop→`setpts=(PTS-STARTPTS)/speed`→concat。也可对全源先zoom再trim，但不能导致不必要的全片重复解码。之后统一静态用户crop→输出分辨率scale→fps。动态几何不改变音频处理链；原片事件不能在变速后t求值。

静态crop含义固定为“在zoom后的W×H视口中取用户既有矩形”，不把原始鼠标坐标再次映射进静态crop。WPF需同一顺序：媒体zoom、固定源视口clip、静态crop、fit/letterbox。可用两层容器，或统一计算 `outputX=fitX+k*(zoomX-cropX)` / Y，而不是独立覆盖RenderTransform。若保持现有even-trunc静态crop，预览也应使用该实际矩形避免最多2px边界差；不要擅自更改用户已确认的crop交互。

FF选择phase用平衡条件树；深度随phase数对数增长，所有数值用InvariantCulture和可往返精度。仍要限制事件数/文件字节数并测最坏表达式，因为平衡树不减少总表达式长度。通过本机FF9的 `-/filter_complex` UTF8文件传入，临时文件任务独占并清理，避免Windows命令行长度限制。

## Sidecar恢复与生产校准

- 唯一发现路径：xxx.mp4同目录xxx.events.json；缺失是普通视频，identity、不报警。不要自动采用其他名字/目录中的旧事件。
- ready必须匹配源文件元数据（至少源名、长度、尺寸、时长/PTS口径；使用既定模型owner的绑定方案），Spec版本受支持、calibration可信、事件完整。派生Program不能成为另一套独立真相；重编译或与事件/Spec一致性核验。
- 截断JSON、未知版本、非法数值/时序/phase、元数据不符、坏校准或超限，统一disabled。preview/export同样identity，明确提示“放大数据无法使用，已按原视频预览/导出”及可诊断原因。不要静默只在某一侧应用，或让视频打不开。
- 单条坏事件不猜测修补；禁用整片zoom保留原MP4/sidecar。正常缺失up只允许由可信录制停止边界关闭，不把损坏JSON当作可恢复。
- 停止先disarm，再等待原输入owner与FFmpeg关闭/视频有效/首输出PTS探测完成后，后台finalize。UI继续泵G1；本次session最终落盘完成才允许编辑器读取或下次录制复用共享槽。
- 同目录唯一临时文件写完整、Sync/Close成功再发布，失败仅删自己的临时文件并报告；绝不删除/覆盖MP4，也不覆盖已存在有效sidecar。不要对Windows的os.Rename作超出平台保证的笼统“断电原子”承诺；首次同名发布可做到reader只在finalize后发现完整结果。
- stderr管道持续排空到EOF，不能在取得首PTS、达到日志上限、超长行或解析失败时退出reader。内存/诊断日志有界且流式解析，锁定第一候选（NOPTS/未知格式立即失信，不能用第二个补位），独立保留必要的首原始整数PTS/encoder0证据。
- 原始epoch PTS不能通过float格式解析；编码前stats_enc_pre的ptsi在B实验已归零，不能替代原始demuxer首PTS。最终ffprobe读取真实首presentation PTS；不满足关联、clock drift/队列完整性时disabled，录制视频仍可正常交付。

## 阶段4离线门槛

以下均由开发者自检后交独立审查与独立测试；本裁决本身不代替它们。

1. 纯Go事件矩阵：长按、10ms短按、入场中松开、退场中换点重按、held重复down、同t顺序、孤立up、区域外/无坐标、停止时held、epoch/drop。所有逻辑边界连续误差≤1e-9、s不超[1,1.5]，每个真实新down目标使用新点。
2. 用同一序列/Program采样比对Go与实际编译C# Horner，边界两侧、随机seek、倒播定位、编辑片段跳转/倍速来源映射；不能只复制期望实现。无GUI运行并如实标注。
3. Raster五组尺寸、角/边/中心锚点；最近整数有效锚点几何径向≤.707107px+浮点容差，三消费端输出整数尺寸/offset相同。不得把此条冒充编码像素或真实GUI一致。
4. 生产等价合成输入首PTS证据，带/不带音轨；保留音频时间戳策略。缺首候选/非0 encoder/NOPTS/大epoch/非零输出首PTS/长行/超量stderr/失败写盘/中途进程错误均有具体失败路径，且能排空、回收、不挂住UI。
5. missing/ready/全部bad sidecar矩阵、文件绑定和Spec版本快照，部分写/读取竞争/失败finalize保留MP4；preview/export的identity禁用一致。
6. WPF无窗口几何组合、裁剪、fit、全屏恢复与dispose/重开重复事件订阅回归；阶段1呈现、阶段3点击和G1旧行为相关离线回归。实际GUI、输入穿透与录屏内容仍标待人工。

上述独立审查/测试无阻断后才进入阶段5。阶段5另测CRF22真实导出、入口/退出/换点/长视频表达式、多片段裁剪/合并/倍速/输出FPS/静音与音画同步，并核对解码图像、帧PTS与时长；exit0不是像素验收。若锚点像素径向<1px目标不能满足，报告实际证据，不能把指标改成每轴或删失超界帧。

## 回滚与未证事项

回滚以禁用新增zoom消费/移除新sidecar接入为单位，原MP4/G1/G2/阶段1—3保持；不回滚用户未提交内容，不替换正式安装包。本轮无新的例行权限确认需求；改变1.5/.25/F2/新按点语义或真实GUI权限才须回到用户决定。

未证：真实F2输入、混合DPI/负坐标/G1共存、实际录制首PTS关联、WPF视觉平滑、真实CRF22像素误差、音画同步、最近整数FF表达式全套输出。已把这些列成门槛，不宣称通过。

参考官方原文（本裁决已查阅，系参数语义依据，非替代本机实验）：[FFmpeg crop/scale/trim 文档](https://ffmpeg.org/ffmpeg-filters.html#crop)、[编码统计与调试参数](https://ffmpeg.org/ffmpeg.html)。
