# G3 阶段4—5独立代码审查
## 最新结论：阶段4—5独立代码审查 PASS

所有本角色发现的阻断项已修复并完成影响点复审，当前无剩余已证代码阻断。最终生产：core E31D555F2021BC4C4F0EDAF587498C1BD802A97886F1C1BC27B38FCDB1D69300；zoom_export FC3CBF947308AB26D660DFA8D16772CB6AC2F13F41A89E02320F4D73426064CD。12文件精确清单见stage5-final-reviewed-inputs.json。

本结论是独立代码审查及针对性离线验证通过；完整AV/尾音/像素最新矩阵由独立测试角色另行签发，真实F2/GUI/混合DPI/录屏内容仍需用户手测。不表示正式发布、正式包替换、提交或合并授权。以下保留完整历史发现与修复证据，旧blocked状态已被本节最终结果更新。


- 角色：/root/zoom_review，未参与功能实现；软件开发L3独立审查。
- 分支feat/g3-editor-experience，基线ec55e89eeca54a37ef5984243a6901daf0c908ea；审查对象为累计未提交代码。SHA256清单随本目录保存，不以HEAD冒充被审查版本。
- 输入：工作区/项目AGENTS、README、inc-20261201-v5需求台账、开发计划/状态、../arbiter/decision.md。
- 正式源码只读，只写本review目录。未提交/合并/push、未替换正式包、未创建HWND、安装真实hook、抓取桌面或控制用户应用。

## 阶段4模型、旁路与预览

范围：zoom_model/sidecar/job/spec及测试；EditorZoom.cs/ps1、EditorPlayback.cs、NativeEditor.ps1、EditorLayout.xaml。已核对新down固定新点、1.5/.25统一spec、短按/退场重按C0连续、原片时间、ceil-even/nearest-positive量化、绑定/错误禁用、暂停seek/全屏/静态裁剪及阶段1回归。

### 已证问题与复审

1. [P1，已修并复审] WinPS Decimal中转改变系数导致1像素差异。case2，640×360、锚点(.99,.99)、t=.536：Go TY[2]为bits4037c28f5c28f5c2（23.759999999999998），WinPS ConvertFrom-Json返回Decimal再cast后为4037c28f5c28f5c3。time/origin/dt的bits均相同，非Horner/FMA差异。Go rawY148.5→149，C#148.49999999999997→148。证据bits-go.log、bits-csharp.log、property-csharp.log。模型owner/主控改为Go派生phase15个及program duration/epsilon的binary64 hex，C#/PS精确还原；没有改EPS/量化公式/像素门槛。property-csharp-fixed.log的12,525样本全部通过。
2. [P1，已修并复审] epoch/drop仅warning/interrupted，finalizedDocument仍ClockTrusted=true，消费者应用不完整事件。capture-integrity-regression.log实证interrupted/trusted=true。当前integrityReason修复后同overlay回归为disabled/trusted=false，事件上限/owner异常亦有失败关闭测试。最后一次bus drop fake回归也通过（capture-final-owner-drop.log）。最终生产顺序已核：cmd.Wait后台finishInput→requestStop→等s.done→汇总最终epoch/QueueDropped/Error→probe/finalize。late WM_CAPTURE_STARTED拒绝绑定；owner清理迟到失败禁用，正常可信interrupted仍可用。capture-final-tests.log的11个TestRecordingZoom top及2个独立overlay回归全部通过。

3. [P2，主控发现并修复，本角色独立复审通过] identity阈值原C#采用s-1<=eps，Go采用s<=1+eps，binary64舍入可不同；C#现完全同构。epsilon-boundary-go.log/epsilon-boundary-csharp.log用阈值相邻below/equal/above精确bits验证：below/equal为identity，above为642×362偏移1，三例全部一致。

### 独立验证

- stage4-fixed-go.log：TestZoom、TestRecordingZoom及独立epoch overlay回归通过。生产等价合成无声/单音/双音：firstRaw整数1700000000000000/1000000→encoder0/30→actualPTS0；诊断开关前后解码framemd5/PTS相同，无真实设备抓取。
- wpf-zoom-fixed.log：2339个实际编译C#/无窗口WPF断言通过，含暂停seek、全屏renderer与旧视频生命周期。
- wpf-presentation.log：64个阶段1呈现/定位/生命周期断言通过。
- independent-properties-fixed.log：5组尺寸640×360/1920×1080/613×359/2560×1440/65536×65536，边角/中心/随机锚点，短按/同时间换点序列，12,525样本；scale范围、crop边界/nearest几何径向界限通过，最大0.707106781px。此为几何证据，不是编码像素或GUI证据。
- property-csharp-fixed.log：同12,525样本以相同time/phase精确bits消费，C#矩阵与Go全部匹配。
- mutation.log：仅在review/mutation复制源码反转held条件，既有repeat/orphan回归立即失败；正式源码未动。
- fullscreen.log及fullscreen/fullscreen-offscreen.png：离屏布局/渲染确认新增SeekHost完整排到viewport外，没有可见全屏控件，故不把这一怀疑列为缺陷。未显示Window，HWND=0。

### 当前结论

阶段4核心离线代码审查门槛通过，无剩余P1阻断；独立测试角色仍须另行签发结果。capture-final-tests.log已覆盖最终封存、barrier/latebind/lateownererror；cli-loader.log已覆盖隔离构建后的实际--zoom-model入口+真实Read-EditorZoom隐藏子进程，ready/legacy/malformed三场景通过。P2诊断日志误提示已修并独立复审：last-recording.log写失败现只记录诊断；diagnostic-log-failure-fixed.log故意以同名目录制造写失败，finalize仍成功、真实loadVideoZoom仍可使用可信旁路，PASS。真实F2/输入穿透/G1共存、混合DPI/负坐标、真实录屏与WPF视觉平滑仍待用户手测。

## 阶段5导出增量审查

本阶段源代码仍在开发，尚未冻结；阶段5门槛未通过，不能交付完整包。只读核对core.go/zoom_export.go/test/media_test及EditorZoom.ps1/NativeEditor.ps1/test-editor-zoom.ps1增量，未改正式源码。

### 已通过的增量检查

- source t在trim之后、settb/setpts之前；Horner系数17位文本、balanced phase tree、统一1+eps、ceil-even/nearest-positive、exact=1及显式尺寸规则符合模型。UTF8 graph文件任务独占、支持-/filter_complex并defer清理；warning写失败明确终止，完成后清理job/error/warning。
- stage5-warning-wpf.log：2344个无窗口断言通过。成功保存/复制路径追加停用warning，失败仍保留错误反馈，未发现此增量的已证问题。
- stage5-actual-avexpr.log：5组尺寸×4个锚点×500Hz，共10000个实际FFmpeg AVExpr的Wq/Hq/X/Y与Go逐项整数相同。此为表达式一致性，不是编码像素证据。
- stage5-max-events.log：最大合法20000事件/20001phase，UTF8 graph共19388040字节；实际FFmpeg解析并输出首帧5.026秒，100ms间隔观测owned子进程peakWorkingSet416882688字节（约398MiB）。55秒Context只约束自有无窗口子进程，未触发超时。是本机成本边界，不代表完整长片性能或所有机器资源保证；未降低MaxEvents或放宽门槛。

### [P1，已修复并复审；以下为历史证据] 多片段音画漂移

A的编码/解码信号测试已报告6段frame-aligned speed1累计音画脉冲漂移108ms、.5倍280ms，多个速度/非对齐切点失败。代码将每段音频分别atempo后独立concat，与video独立concat。

本角色独立纯音频反证（stage5-audio-per-segment.log）：同源0.5—1.1秒片段，不加atempo为28800sample/.600000s、脉冲.300104s；atempo=1变为27776sample/.578667s、脉冲.280250s，每段少1024sample/21.333ms。atempo=.5/1.5/2的实际长度分别1.144/.386667/.280000s，理想为1.2/.4/.3s。输出为原始PCM，没有再次AAC编码，故不是仅用AAC包时间解释的测试误差。六次独立filter收尾损失经audio concat累加，足以解释aligned1片尾128ms短缺及108ms信号漂移。

非帧对齐仍有独立视频风险：各段setpts=PTS-STARTPTS把第一帧实际源PTS与逻辑segment.Start的差重置；video concat按实际可用帧推断段长，audio按采样边界段长，两条时钟并不天然相同。仅移动atempo不能据此宣称完整修复。

### 补充裁决的候选判断（尚未实施/证明）

1. 保留逐段源时间zoom，先按原始速度拼接，再只做一次全局video setpts/speed与audio atempo；speed1跳过atempo。这样消除每次atempo的累计收尾损失，末端可按逻辑总长补/裁音频。但必须实测非帧对齐视频段长，不能把音频尾部补齐当作内容同步证明。
2. 视频/音频成对concat后统一变速，比两条独立concat更容易共享段边界。风险是concat取实际较长流的时长：当视频帧覆盖超过逻辑段长时仍可累计偏差；静音/无音源也必须保持相同视频时间，不能因有无audio改变视频边界。需要覆盖每段帧数取整的两侧，而非只覆盖当前.576秒样例。
3. 明确绝对输出时间表：对属于第i段的源帧，out_t=(此前逻辑保留时长总和+source_t-segment.Start)/speed；source t求zoom后再映射。音频按精确样本边界拼接后只全局atempo并校核总长。这避免video concat从帧数量猜测边界；可用保持绝对PTS的合流/选择路径，须验证输出初始不足一帧的空隙、VFR/CFR、帧排序、fps输出、静音/无音源和长片复杂度。它比当前局部patch影响更广，应先由独立arbiter结合实证裁决。

裁决前不改正式导出实现。之后须重跑同一首末信号、段边界、倍速和端点PTS测试，门槛仍为约定一输出帧+一AAC包，不能通过扩大门槛、只测exit0或放弃非对齐切点来签发通过。多锚点CRF22编码像素、静态裁剪、真实完整GUI仍未由本角色宣称通过。

### 补充裁决接续

已读取并确认以../arbiter/stage5-av-supplement.md为增量基线：单路video select+绝对逻辑输出PTS、原速audio concat后一次global atempo（speed1跳过）、独立0.25秒audio lookahead及逻辑D末端裁切；不采用多路video interleave、video concat或-r。BSF须显式保留PTS/DTS，并以正式冻结源码及编码媒体重新签发；目前未宣称修复通过。

待核媒体口径：有B帧MP4的ffprobe packet.duration可能按解码序列重建，max(PTS+packet.duration)未必是edit-list后的呈现结束。后续须同时核streamStart+duration、sameargs framecrc、packet PTS/DTS/payload和BSF duration改动，不能以单一重建值误报，亦不能只用stream.duration替代全部证据。此点等待独立arbiter确认后的实测基线，门槛不放宽。
### 正式冻结版本复审（E31D555F / 7955A39A）

12核心文件已逐项核对stage5/production-freeze.json一致。单路select/绝对T映射、N0例外、原速audio concat+全局tempo skip1、独立.25 lookahead与明确保留PTS/DTS的BSF符合补充裁决；3个正式graph/unit异常回归通过（stage5-fixed-unit.log）。

完整有声资源测试stage5-resource-final.log：60s 640×360/30fps+48k AAC源、1.25倍、真实zoom，全部输出MP4。头1秒+尾1秒为104767488B/0.688秒，头30秒+尾1秒106491904B/3.251秒，200cuts各.1秒124145664B/14.495秒，未见随保留视频帧量线性增大的缓存。完整结果resource-final/complete-resource.json，所有子进程55秒上限且只操作自有无窗口子进程。

[P1，未修] fps生成末端PTS越过逻辑D，BSF max(1)掩盖越界包。
独立source320×180/30fps、3.2s、CRF22，cuts[.137,1.113)和[1.537,2.981)：
- 30fps/.75倍，D=3.226666667，末presentation packet PTS=3.233333，BSF把duration钳至1微秒；stream呈现end=3.233334（超6.667ms）。违反D>末PTS的显式裁决条件。
- 60fps/.5倍，D=4.84，MP4 streamStart+duration=4.866667，超26.667ms，大于一60fps帧16.667ms。此为edit-list后的真实呈现边界，并非ffprobe packet.duration重建误判。
证据stage5-bsf-final.log、stage5-bsf-matrix.log及bsf-final/fps60-speed0.5-bsf.mp4。独立探针stage5_bsf_review_test.go把sameargs framecrc、packet PTS/DTS/SHA256、解码画面checksum、MP4 presentationEnd组合验证，已完成的24fps六速及部分30fps的PTS/DTS/payload均保持；矩阵正在保留全部失败继续完成，不放宽断言。根因候选为fps之后没有逻辑D输出边界裁切，duration-only BSF不能去掉PTS已>=D的帧；已报告主控等待裁决，不改正式源码。
### 本轮最终接续结论

阶段5仍为blocked，不签发PASS。stage5-bsf-complete-matrix.log和bsf-final/bsf-results.json已完成全部18格：24/30/60fps×六速，全部有无BSF的framecrc PTS/DTS/CRC、MP4 packet PTS/DTS/SHA256、解码画面checksum相同；B帧重排确实存在。30fps/.75、60fps/.5/.75/1.5共4格存在PTS>=D，其中60fps/.5真实MP4呈现尾超26.667ms，超一60fps帧，构成硬阻断。主控已向用户报告并取得独立arbiter确认：所有post处理（含fps）后增加trim=endD半开边界，不能用duration-only BSF的max(1)掩盖越界帧，正式最小修尚待新hash复审。

另一个生产边界问题由实现者A独立实证、已交arbiter：settb后的浮点T与原segment.Start比较可选错offset，第二段首帧跳远后PTS倒退，VFR丢帧；缓存整数边界对照恢复全部54帧，正式规则仍在裁决。本角色已从当前代码核对其成因一致，但未把A缓存复现冒充自身独立运行。后续复审需核对与100ns/AVTB重缩放相容的通用整数判段规则，特别是select已接受的首帧不能再次因边界舍入选前段。

当前生产基线仍是旧冻结core E31D555F2021BC4C4F0EDAF587498C1BD802A97886F1C1BC27B38FCDB1D69300，export 7955A39A925E3C1F9C47CA3725D6B0AAF37F92FCA3FBF33055655EE1A1455F1D。全部证据只写本review缓存，未改正式源码、未启动GUI或真实hook、未替换正式包或Git操作。由主控发送新生产hash后继续影响点复审，原资源/最大事件/表达式证据保留且须按实际差异决定必要重跑。
## 最终时间边界修复复审

读取并遵循stage5-boundary-supplement.md。代码先保持源t select/zoom，随后Q=100ns，用Go math.Round编译source start key及未量化逻辑prefix-offset，平衡树用integer PTS判段，setpts=(PTS+offsetTicks)/speed；仅N0提前至0；全部post（含FPS）之后trim=endD，再由明确保留PTS/DTS的BSF只裁剩余包duration。最终guard将round key/end/prefix/offset限制在finite且abs<=2^53-1，独立TestZoomExportExactIntegerRange通过（stage5-integer-guard-final.log）；该最后guard不改变正常媒体算法，不重复已通过媒体矩阵。

### FPS越界及BSF闭环

stage5-bsf-fixed.log与bsf-final-fixed/bsf-results.json：24/30/60fps×六速共18格全部通过，原4格越界PTS完全消失（outsidePTS总数0）。所有格保留真实B帧；有无BSF的sameargs framecrc PTS/DTS/CRC、MP4 packet PTS/DTS/SHA256、解码画面checksum逐项相同，只允许原包超过D的duration被裁。MP4 track呈现正向超D最大0.667us，不超过1us track tick；负向不足均小于一输出帧，未把重建packet.duration的max误当edit-list后呈现结束。

### 源帧和通用rational参考

stage5-rational-final.log及rational-final/rational-results.json：96格=实际原60fps素材/60000-1001/30000-1001/24000-1001四种帧率×两种cutset（含一般小数切点）×六速×zoom/nil。用ffprobe整数源PTS与timebase构造math/big.Rat精确参考，全部输出帧数等于原源选择数、PTS严格单调，非首帧时间相对精确逻辑映射最大误差0.52us，低于原1us门槛。原先54→40的60fps case，在全部六速、zoom/nil中均保留54帧。

旧资源/最大事件/轴求值证据按实际未变范围沿用，不重复全量资源：最终差异没有引入多路video、按帧量增长的缓存或新放大公式。正式源码只读，本角色所有脚本/日志/缓存仅写review目录；未运行GUI、真实hook、桌面录屏，未替换正式包、提交、merge或push。