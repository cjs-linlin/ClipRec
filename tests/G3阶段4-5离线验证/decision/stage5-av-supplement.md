# 阶段5音画阻断补充独立裁决

2026-12-01，`/root/zoom_arbiter`。只读正式源码，仅写本arbiter缓存并运行自建无窗口FFmpeg子进程；没有桌面、录屏、设备、正式包或Git操作。本补充覆盖decision.md中“逐段视频concat”的时间组合建议，不改变R17/模型/阶段4已过门槛。

## 最终裁决

**采用单路视频select + 绝对逻辑时间映射；音频原速拼接后只全局变速一次。拒绝共享同一解码输入的多分支interleave。** 已有segments经validateSegments保证按原片顺序、互不重叠，支持此简化；不能悄悄把它扩展到未来重排/重复片段。

根因有两条：逐段atempo的WSOLA收尾短缺经独立audio concat累加；逐段video STARTPTS重置丢失首帧对requestedStart的量化残差，再由concat按实际帧尾推段长。zoom/nil对照误差相同，不能修改Zoom系数或偏移掩盖它们。

## Graph和接口

设第i段为[s_i,e_i)，d_i=e_i-s_i，L_i为之前逻辑d的总和，c_i=L_i-s_i，D=sum(d_i)/speed。

- video仅一条：[0:v] trim(firstStart,lastEnd) → select(source t属于任一保留段) → 共享zoom原片t → settb=AVTB → setpts=(T+c_i(T))/speed/TB → 静态crop/输出尺寸/fps。
- selector和offset均用按source区间划分的平衡树；selector在每个叶子明确gte(start)*lt(end)，不可用inclusive between把边界帧选两次。select不重置PTS。offset可以按段起点查表，因为输入已先select，gap上的查表值不会输出。
- source t求zoom仍在setpts之前，原Origin/coeff不变。一个源帧只到达一条视频路径，不能以split/interleave重新引入全片帧缓存。
- 第1输出帧若有正ceil残差，允许**只把全片第1帧**的PTS提前到0，例如setpts外层if(eq(N,0),0,...)；不对后续帧/每段/音频再减STARTPTS。此为首次显示的小于一源帧量化约定，不能掩盖VFR异常大空隙。
- audio每段只在原速下精确trim、asetpts到0，再纯audio concat；speed=1完全跳过atempo；其他speed在拼接后只调用一次atempo。
- 为保留WSOLA末尾内容，concat后在atempo前提供有限静音lookahead，缓存证据支持0.25秒：`apad=pad_dur=0.25,atempo=speed,apad,atrim=duration=D`。末尾apad只能兜底长度，不能当作声音保留证据。speed1不需要lookahead且跳过tempo。lookahead不在输入头部加延迟、不移PTS、不改变最终D；它是独立的导出音频常量，不能绑定ZoomSpec.transitionSeconds（两者0.25仅数值巧合）。
- builder可继续返回graph string；video和audio引用同一份已核验segments/prefix/speed/D。新增尾部BSF命令由runExportWithZoom的统一命令组装负责，不改变ExportJob/sidecar接口。

## 视频最后packet duration

本机FF9不允许 `-r` 与 `-fps_mode vfr` 并用，实测exit1：contradictory。不能按“fps hint不改VFR”的假设实施。

单路映射保留了正确PTS，但最后packet可能仍带原30fps的33.333ms duration；非对齐1.5x/2x时视频尾部超逻辑D约24.666/26.832ms，大于相应22.222/16.667ms帧。因此仅8格AV通过还不等于尾部一帧门槛通过。

可实施的本机实证修正是只裁视频packet超过逻辑结束的duration：

`-bsf:v setts=pts=PTS:dts=DTS:duration='min(DURATION,max(1,ceil(D/TB)-PTS))'`

D以17位往返精度写入，TB为该packet输入timebase，保留至少一tick。**必须显式pts=PTS:dts=DTS**；setts默认ts=TS并非“PTS/DTS都原样”，仅写duration的初试破坏B帧PTS并少2帧，已纠正和重测。duration是编辑边界裁切，不是delay补偿，也不重写音频时间。

修正后同8格，帧数与baseline逐一相同（108或102），每帧PTS maxchange=0；非对齐4速度视频尾误差全部0，对齐最大1µs。检查D>最后presentation PTS且duration有效；有NOPTS/异常包不得用max(1)掩盖错误。最终生产测试还须核对DTS、packet payload/解码图像和不同输出FPS。

## 实测证据

### interleave资源反证

`interleave-resource.py`，60s、640×360、30fps合成源MP4，owned FFmpeg仅输出第一帧，10ms轮询系统记录的PeakWorkingSet；每进程60s上限，全部exit0。

| 保留片段 | concat峰值/首字节 | interleave峰值/首字节 | 单路select峰值/首字节 |
| --- | --- | --- | --- |
| 头1s+尾1s | 20.07MB / .112s | 31.74MB / 1.113s | 19.72MB / .104s |
| 头30s+尾1s | 20.08MB / .110s | 356.97MB / 1.330s | 20.08MB / .113s |
| 60段各.5s | 21.25MB / .133s | 352.66MB / 2.189s | 20.23MB / .115s |

这是实测随已保留帧量增长的缓存，而非纯理论风险。原型interleave短片8格通过仍不能用于生产。结果位于resource-probe/results.json和streaming-probe/resource-results.json。首帧探针不能冒充完整长片全程峰值证明；生产还需有声/完整输出资源回归。

### 单路AV/映射

`streaming-probe.py`，对同一独立测试角色source.mp4：6段，frame-aligned与非aligned，.5/1/1.5/2，CRF22、AAC192k。zoom使用本段原始事件处于hold时的真实1.5x固定锚点几何；不是瞬态phase/全部像素验证。

8格全部通过既定“一输出帧+一个1024/48k AAC包”AV门槛；检测全部6个flash/pulse，视频相对绝对逻辑sourceMap误差≤1µs；首尾AV漂移最大11ms，非对齐没有逐段累计76ms视频偏移。首PTS均0。

`tail-probe.py`在同8格使用显式保留PTS/DTS的setts修正，全数帧数/PTS不变、videoEnd相对D误差≤1µs。源r_frame_rate只用于报告，未给生产硬编码30fps或切换CFR。

### 音频尾部真实内容

`audio-tail-probe.py`：3.6s原速音频，低背景tone，最后20/40ms强1000Hz pulse；4速度，lookahead=0/.1/.25/.5，32格PCM。

- .5x、末20ms pulse应约40ms：只after-pad时可检测21ms且最后20ms RMS=0，虽然总345600 samples正确；tempo前0.25s lookahead后42ms，尾RMS约5137。
- 末40ms pulse的.5x输出从81ms/低尾能量变为90ms/明显尾能量；WSOLA本身可扩散/微调短脉冲，不能拿长度等式要求逐样本时间伸缩。
- speed1跳过tempo，20/40ms准确保留；1.5/2尾pulse都存在，onset误差小于3ms。

`audio-tail-aac-probe.py`进一步做20/40ms×4speed×无/0.25s lookahead的16格AAC192k编码/解码。相同“总样本正确但末声音被吃掉”反例和lookahead恢复均复现；.5x末20ms pulse尾RMS 0→5133，其余速度尾pulse保留。结果在audio-tail-probe/{results,aac-results}.json及m4a。当前只覆盖48kHz和这些尾信号，最终回归要加44.1kHz、短片/不同tone/实际包含尾signal的多段视频导出，不宣称任意音频完整保真。

## 修复实施与重新签发门槛

主控已先报告AV及interleave资源阻断，可在既有授权内按本裁决修复，不需要为例行实现再次求许可。正式修改限定export/core与必要媒体元数据/测试，不改变已冻结capture/模型/WPF语义，不替换正式包或提交。

1. 原16格zoom/nil与独立角色AV矩阵重跑，逐段至少6个信号；每信号AV、首尾AV漂移及audio/video端点差均守原“一输出帧+一AAC包”门槛。不能只看首尾两个或补齐样本数。正式回归必须覆盖现有UI全部六速0.5/0.75/1/1.25/1.5/2，包含AV与tail矩阵；本裁决缓存仅跑0.5/1/1.5/2，不宣称另两速已测。
2. 全部非首帧PTS符合(source_t+c_i)/speed，≤实际encoder timebase一tick误差；首帧提前量单列，非aligned每段不累计。最终videoEnd与D误差≤一输出帧，audio sample长度与D误差≤一个采样点（AAC容器/解码padding需另解释）。
3. Setts必须显式保留PTS/DTS，比较有无BSF帧数、packet PTS/DTS及解码payload，确认仅跨过D的packet duration改变；正常B帧次序、24/30/60输出FPS、0.5—2x均覆盖。不能通过-r改成CFR绕过。
4. 真实视频最后20/40ms加audio强信号和可辨视频标记，最终AAC解码有尾声；检验lookahead不会移动中间/头部音频或把尾巴截走。静音/无音源保持相同video时间表，不能加假audio carrier决定视频边界。
5. 60s长gap/长保留/多cut完整输出及有声资源probe，不得再引入按保留原始帧数线性增长的多路video缓存。200cuts和最大20k events平衡表达式解析/首帧边界重新跑必要变化，不用短片通过替代。
6. 保留原zoom原片t、动态/半像素/边角CRF22像素、静态crop/尺寸、fps、warning与旧视频回归；独立审查/测试针对正式修复后源码签发，不以本缓存原型代替。

官方参数依据：[FFmpeg interleave/concat](https://ffmpeg.org/ffmpeg-filters.html#interleave_002c-ainterleave)、[setts duration/PTS/DTS/timebase](https://ffmpeg.org/ffmpeg-bitstream-filters.html#setts)。最终效果与资源结论以上述本机命令/结果为依据。
