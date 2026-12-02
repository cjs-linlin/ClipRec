# 阶段5独立离线测试门槛

结论：**PASS**。最终已无剩余已证离线阻断，可据已授权流程交整合手测包。真实F2、混合DPI、可见WPF播放/全屏、真实成片与剪贴板仍由用户人工验收；本结论不授权正式替换、Git提交、合并或push。

## 受测版本与冻结

- 独立测试：zoom_test，未参与正式实现，仅写本independent-test缓存；项目分支feat/g3-editor-experience，HEAD ec55e89eeca54a37ef5984243a6901daf0c908ea。
- 最终core.go：E31D555F2021BC4C4F0EDAF587498C1BD802A97886F1C1BC27B38FCDB1D69300；zoom_export.go：FC3CBF947308AB26D660DFA8D16772CB6AC2F13F41A89E02320F4D73426064CD。
- 最终生产清单聚合SHA256：0FAF3F142F3AAEFEE43AA43E6638EBE522B7D89D589168ED4EA4E544516613C7，final-guard-before-production.json与final-guard-after-production.json一致。stage4捕获、时钟、输入、模型、旁路与原呈现器/布局冻结项逐文件核对未变。
- 最终普通console helper SHA256：C05647BCB565785CBC26905415D1F0AA2A474438A7546D872A2BA707EF9A2999。只运行--render/--zoom-model等离线入口，未正常启动应用。
- 大部分媒体矩阵在1DC8EB72…算法版执行；最终FC3…只增加精确整数范围guard。guard_diff.py反向仅还原exportLogicalDuration及新增const，即精确恢复1DC8…完整文件SHA，证明媒体算法字节未变；最终guard版另重编译，独立跑12组边界、10项兼容及14项安全Go测试。
- 三处正式EXE均保持7F9B953FBE4CE7DF7AF14DFC4A75A55911B09233CD5788661FC9DF4B43D2445A，没有正式替换或Git变更。

## 音画与理想源时间映射

- 实际CLI、合成六闪光/六音脉冲、帧对齐与非整帧六段、zoom/nil、六档UI速度0.5/0.75/1/1.25/1.5/2，共24组全部通过原音画门槛。
- 所有六个信号都检测并核对，没有只看首尾或用文件存在替代。首末AV漂移最大11ms；理想source rational映射最大误差0.444445µs，保留原1µs门槛。源时间来自整数PTS/time_base，不用六位时间文字代替。
- 实际帧PTS与raw解码使用passthrough一一核对，无补帧误测。MP4 track呈现终点不超过逻辑D加一track tick，允许少于一输出帧的尾部量化余量；AAC解码padding、轨道声明长度单列。
- 证据：av-20261201-235221/av-results.json、source-signals.json、24个job/输出MP4。

## 54帧丢失反例复验

- 最终guard helper对原640×360/60fps源、segments[.6,1.1],[1.35,1.75]，zoom/nil×六速度，共12组全部54帧、PTS严格递增，无PTS达到/超过逻辑D。
- 独立Fraction精确参考，误差最大0.444444445µs。原40帧/14帧丢失反例已关闭；不把合法帧丢失与末trim去除越界帧混淆。
- 证据：frame-boundary-20261201-235601/frame-boundary-results.json及12个最终输出。

## 编码像素与剪辑状态

- 最终算法版9组共1386帧全部通过：.99/.99、1000fps密采样900帧含.536秒半像素边界，hold中切入六速度、静态crop及短按重锚。
- 全部帧保留测量，零marker丢失、零预计越界；固定锚点最大径向漂移0.716914px，解码质心相对Go模型最大径向误差0.368441px，均小于1px，没有改成每轴或删掉超界帧。
- 静态crop输出320×270；输出设置另核对1280×720/24fps/H264/SAR1。
- 证据：pixels-20261201-235221/pixel-summary.json，每组完整program/每帧源时间、输出PTS、模型/实测质心与最坏PNG。

## FPS与BSF、MP4呈现终点

- 实际生产CLI的24/30/60fps×六速度18组全部通过，无PTS>=D，呈现轨道end<=D+一track tick。已复现并关闭30fps/.75x原生成越界帧问题；post后的半开trim负责去越界帧，BSF只裁合法包duration。
- 另18组有B帧BSF隔离实测：framecrc逐packet DTS/PTS/size/payload CRC不变；MP4逐packet PTS/DTS/size/SHA256不变；解码帧hash不变。只duration按逻辑D裁切。
- framecrc编码元数据、MP4 stream/edit-list trace、format.duration分层保存。max(PTS+MP4 demux packet.duration)仅列为诊断，不误判其为呈现终点。
- 证据：fps-20261201-235218/fps-results.json；bsf-20261201-235235/bsf-results.json及before/after framecrc、MP4 trace。

## 真实短尾音频

- 48k/44.1k、末20/40ms脉冲、全部六速度，24个真实视频AAC导出已执行。原21项EOF窗口检查通过；3项0.5x低EOF RMS已按独立完整包络与能量证据关闭，原失败记录保留。
- 无lookahead的20ms源脉冲在0.5x仅剩21ms；0.25s lookahead后48k/44.1k分别恢复43ms包络跨度（42/41ms active），PCM与AAC一致。44.1k/40ms从70ms恢复93ms。声音存在且原AV门槛不变；末10ms静音来自WSOLA整体提前/扩散，不能独立判定内容被吃。
- 仍不宣称任意音频逐样本保真。依据独立补充裁决stage5-boundary-supplement.md第4节综合判断，没有增加AV容差或把总样本数充足当作尾声存在。
- 证据：tail-20261201-233821/tail-results.json；envelope/summary.json、每1ms完整包络、PCM wav、AAC m4a和对照滤镜。

## 兼容、警告与原导出回归

- 最终guard helper的10项通过：坏/失配旁路明确警告且解码音视频与legacy一致；旧视频清除旧warning；有效zoom分辨率/fps；静音；无音源；warning写失败先中止；临时滤镜清理；mute及无音源与有声路径视频PTS逐一相同。
- 14项显式安全Go测试通过，包括5项export/整数guard测试、8项旧导出/裁剪/原声/静音/延迟音频回归和1项独立最大策略真实导出。没有运行默认全量或两项建HWND旧测试。
- WinPS5.1 STA的2344条共享模型/WPF组合断言通过。阶段4冻结的1208时间轴、64呈现与其余旧回归证据继续适用，未重跑无关循环。默认vet既有Win32 unsafe.Pointer告警仍保留，未声称默认vet全绿；本次Go测试显式-vet=off。
- 证据：compat-20261201-235601/compat-results.json；final-go-result.json、final-go-whitelist.json、final-go.jsonl；wpf-final.log。

## 资源与策略上限

- 60s、640×360/30fps有声音源，完整输出而非只出首帧：头1s+尾1s FFmpeg峰94.72MB；头30s+尾1s95.29MB；60cuts100.82MB，分别完整输出60/930/900帧，没有出现保留视频帧量导致的大幅缓存增长。
- 必要200cuts重测采用合法.10s片段，完整600帧，11.66s，FFmpeg峰112.97MB，视频/音频尾部符合边界。最初恰.08s夹具被旧浮点范围验证拒绝是测试输入问题，已换合法夹具，不冒充产品失败。
- 独立最大20000 events/20000 phases，实际19,389,679字节UTF8滤镜文件由本机FFmpeg解析并编码40帧成功，用时5.512s；没有通过命令行直接传入巨大表达式。只证明该最大策略合成例，不宣称所有极限组合或任意长片性能。
- 证据：resource目录中的resource-results.json；resource-20261201-235320/resource-results.json；maximum-policy/maximum-result.json和实际滤镜/输入/输出。

## 失败闭环与边界

此前真实阻断均保留原证据：逐段tempo短尾累积、FPS生成越界PTS、AVTB浮点分错支丢14帧，均在独立新矩阵关闭。原像素测试六位时间文字舍入、raw默认补帧、B帧demux duration误判及EOF单窗口不足等测量问题保留说明，没有通过扩大容差遮掩。

全部媒体为缓存内合成夹具；未使用CUA、真实全局hook、桌面采集、输入模拟、可见窗口或用户数据。可见桌面交互/混合DPI及整合包人工体验不属于本离线通过结论。

机器摘要与全部证据路径见stage5-gate.json。
