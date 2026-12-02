# 阶段5呈现边界与整数时间补充裁决

2026-12-01，独立裁决 `/root/zoom_arbiter`。正式源码只读，仅运行自建无窗口缓存原型。本补充更新stage5-av-supplement.md的终点测量与setpts精度约定，不改用户门槛、zoom系数或Raster规则。

## 1. MP4呈现终点分层

已直接核对A证据 `TestZoomExportPacketDurationAndFPS-2700564659/tail-bsf-framecrc.txt`、`tail-mp4-trace.log`：最大presentation PTS=2416667的编码包经BSF后duration=3333；trace明确elst duration2420000/media time83333，stream duration2.42。此例没有38ms真实呈现越界。

含B帧时，MP4解复用器可能按next DTS重建packet.duration，max(PTS+该duration)和decoded frame duration都不能单独当作编辑后呈现终点。

测试分层：编码/BSF输入元数据用framecrc或同等packet trace核对PTS/DTS/payload及目标包duration；封装结果用track时间基下stream.start+duration及实际edit list核对呈现边界。格式format.duration可能受movie_timescale约1ms取整影响，只另行报告，不替代track门槛。仍要求呈现结束不超过理想D加一track tick；这不是放宽1帧或38ms。

原tail-probe中的8格packet/frame末时长结果保留为当时证据，但不得把该测法推广成所有B帧MP4的呈现终点定义。

## 2. 真正FPS越界帧的最小修正

30fps/.75x的实际frame PTS3.233333>D3.226666667是产品边界缺陷，不能用BSF duration=max(1,...)使越界包合法化。

所有post滤镜（特别是fps）之后统一加最终半开 `trim=end=D`，再编码/BSF。fps=0也保留同一防御性末trim。它删除FPS生成的PTS>=D帧，不改变仍合法的帧PTS/DTS，不移动音频，不设置-r/CFR，不放宽门槛。

先按最终半开边界去帧，再由BSF裁合法最后presentation包跨越D的duration。分别检查“无越界帧”与“呈现轨道终点”，不可用后一项掩盖前一项。54→40合法源帧丢失与此完全不同，不能把丢掉的14帧称作正确末trim。

## 3. 合法源帧丢失的整数时间修复

A实证：settb=AVTB后T=1.35略小于17位literal1.3500000000000001，offset分错支，产生倒退PTS，VFR丢14帧；其整数分支原型修复了数量。本角色另做实际FFmpeg/编码/ffprobe精确rational参考，脚本precision-probe.py、结果precision-probe/results.json。

24格 = zoom/nil×现有六速(.5/.75/1/1.25/1.5/2)×两个中间timebase。全数源选择54帧、编码54帧、PTS严格单调。Q=1e6即使改了整数分支，在.75x仍有1.111112µs理想参考误差；Q=1e7全部小于0.444445µs，保留原1µs门槛。zoom=true采用A保存的实际zoom graph前缀，原系数与几何未改。

可实施精确规则：

1. 先保持原片t做select/共享zoom，之后 `settb=1/10000000`，避免改变模型取样源时间。
2. Go编译时Q=10000000；每个分支key_i=`math.Round(segment.Start*Q)`。
3. 保留原始未量化segments计算逻辑prefix，offsetTick_i=`math.Round((prefix-segment.Start)*Q)`。不要先round每段duration再累加，否则200cuts可累积偏差。
4. 平衡树使用`lt(PTS,key_i)`，全部key/offset按整数十进制写入；setpts为`if(eq(N,0),0,(PTS+offsetTick(PTS))/speed)`。不再通过T与秒literal比较，也不用T+秒offset进行消减。
5. math.Round明确half-away-from-zero，负offset同样遵循；不使用ceil、EPS补丁或修改boundary literal末位规避单例。
6. 终态encoder timebase仍1/1000000，最终trim/BSF依前节。内部100ns是额外精度，外部API/sidecar/模型时间语义不改。

整数tick进入FF表达式后应保持在binary64的精确整数范围abs(tick)<=2^53；Q=1e7约28.5年，远大于正常录像。若将来允许超范围素材，应拒绝不可信映射而不是静默失真。本次实测证明上述24格，不把“理论≤.6µs”当作所有rational帧率/任意JSON切点的普遍已证上界；后续仍按原1µs实测门槛。

select目前在转换timebase前仍使用原source t，其已有行为与zoom一致；本次只修offset错支。任何后续打算将select也转整数tick，必须评估边界前50ns纳入等离散化影响，不以本裁决自动授权改变它。

## 4. 音频尾部测法

末20ms脉冲在.5x经WSOLA可整体提前约20ms，因此EOF最后10ms RMS=0不单独证明内容被吃。按完整包络跨度、能量、实际尾pulse存在和原AV门槛综合判断。已给的独立44.1k/48k包络证据表明lookahead后恢复完整pulse；维持独立导出音频lookahead常量，不与ZoomSpec.transitionSeconds耦合。

## 当前状态

可按上述最小修接入：末trim、Q=1e7整数offset、修正测试测量分层。保持既有CRF22/B帧、原片t、正式包和用户权限边界。正式实现后的六速/24-30-60fps/无FPS、全部zoom/nil、旧视频、AV、整数源时间参考与末packet/track/editlist仍由新版本独立审查/测试签发，不以缓存原型直接签交付通过。
