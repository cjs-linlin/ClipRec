# 阶段4独立离线测试门槛

结论：通过阶段4离线门槛，可进入已授权的阶段5实施。此结论不替代真实F2、混合DPI、视频播放及成片体验的用户人工验收，也不构成正式替换、提交、合并或push授权。

## 角色、版本与冻结

- 测试角色：zoom_test，未参与正式代码实现；只在本独立测试缓存写入脚本、overlay、夹具、构建与证据。
- 工作目录：D:\AI-Workspace\Projects\录屏剪辑工具；分支 feat/g3-editor-experience；HEAD ec55e89eeca54a37ef5984243a6901daf0c908ea，累计阶段1—4未提交代码。
- 最终68文件源码清单聚合SHA256：617278BD06F0CA6FDC6F28D6FDA1F97D58CCA2C3533E0491DC5DFF7C4FBE5C3D。frozen-final-before.json 与 frozen-final-after.json 一致；逐文件哈希见两文件 sources。
- recording_zoom.go 最终SHA256：EDD12916FF41CD028B639D97A3F98E4E2282D0C74C33C5A5A99A92BC92ACBB44。
- EditorZoom.cs 最终SHA256：354CCBC645737A629569EA6F106D2BA738FE0204DD84F8383B9E6FD2E0A797F5；test-editor-zoom.ps1：B07D445125BA22D47E1BC3881008DCE30033312E33F835CF9D1033DD09FAA804。
- core.go 保持648EFFC71858D1BDACEAAD90D3562BFFDA2DBD52D7FAC80962B7642F90850D19，git diff无变化，阶段5尚未实施。
- fresh正常ConsoleHelper编译SHA256：31D4CC0CE6C8344350BC5A2DBDB1F22A6CEBE3547055EE8C1A82D64DC6CF6043，仅使用离线入口；未正常启动。

## 安全清单

- 使用项目自带Go/FFmpeg/ffprobe，CGO_ENABLED=0、GOPROXY=off、GOSUMDB=off、GOTOOLCHAIN=local；不安装依赖。
- 先读新增测试；Go仅执行落盘明确白名单，绝不默认全量。排除TestSelectionCancelWithoutFocus、TestLauncherAndSelectionDismissal两项真实HWND测试。
- GuardExecutableInheritedHandleHandshake仅fresh正常console helper、--cursor-guard、armed始终未置位；不改变系统光标、不创建桌面窗口。
- 输入/lifecycle仅注入fakeRecordingInputAPI、fakeClickBackend、控制通道或自身ABI trampoline；不安装真实全局hook、不发送OS输入。
- 媒体使用lavfi/离线PNG；不抓屏、不启停用户应用。没有CUA、鼠标键盘模拟或Win32桌面控制。
- WPF在WinPS5.1 STA移除ShowDialog后加载/布局，断言HWND为0；没有触发真实窗口显示、文件夹或剪贴板操作。
- 安装目录、项目运行目录、build目录三处正式EXE均保持7F9B953FBE4CE7DF7AF14DFC4A75A55911B09233CD5788661FC9DF4B43D2445A。

## 模型、旁路与CLI

- model-result.json：13项显式测试通过、无skip。覆盖短按、重按新点、重复键、取消、边缘量化、参数策略、精确binary64传输、旧视频、源身份、首PTS、损坏/超限/未知字段、原子替换失败与同目录旁路。
- 实际fresh EXE的--zoom-model经生产旁路读取，再由正式EditorZoom.ps1和实际编译EditorZoom.cs消费：有效放大、缺旁路旧视频安静正常、坏旁路明确禁用、子程序不存在明确禁用均通过。证据actual-cli-result.json及run-extra.ps1。
- 真实Read-EditorZoom对有效旁路得到.25秒矩阵1.33333333333333,0,0,1.33333333333333,-.166666666666667,-.166666666666667；无临时job/output/error泄漏。

## 录制校准、collector与生命周期

- capture-result.json：11项顶层测试通过，含0/1/2音频生产等价离线子例及输入完整性、late-owner-error子例，无skip。
- 保留生产编码、默认帧率、audio codec/amix和时间戳归一化，仅采集设备改lavfi。三种音频首原始PTS均1700000000000000/1000000，首encoder=0/30，首成片PTS=0，B帧0。诊断verbose链与旧error-only链的解码视频/音频framemd5及帧时间相同；未加copyts或音频时间戳过滤器。production-pts含MP4、JSON、probe、保留日志与framemd5。
- 覆盖repeat/短按/新锚点、区域和toolbar过滤、injected输入、原生延迟校正、未知/回退时间、输入丢失epoch、事件上限、writer非阻塞、final覆盖checkpoint、stop/owner等待与禁止late bind。
- repeat-result.json：4项关键生命周期各20轮，共80个顶层pass。
- 独立overlay额外3项各20轮，共60个顶层pass：停止后、owner完成前才出现的最终epoch必须禁用（含先验证可信时钟的正对照）；最终QueueDropped/owner错误必须禁用；仅last-recording.log写失败（把该路径建为目录）时有效侧路仍可信可load。
- 最后诊断日志分类修复后重新编译、重跑11项capture及全部60个独立overlay通过，证据extra-go.jsonl。

## WPF与阶段1—3回归

- 12组PowerShell回归通过：json-array、composite、merge、crop、timeline-click、editor-behavior、editor-settings、editor-timeline、editor-presentation、editor-xaml、editor-zoom、app-icon。
- epsilon精确/相邻binary64边界最后修正后，重跑2342个Go/C#和WPF组合断言、64个呈现器断言通过。包含暂停seek即时放大、letterbox偏移、固定视口先裁切再静态crop、全屏放大render生命周期、旧视频生命周期、无媒体jobs/HWND。
- 最终EditorZoom.cs另独立复跑12525个Go/C#矩阵样本，通过5种尺寸和混合重锚序列，未实例化Window；property-csharp-final.log。
- 旧56项安全Go白名单回归全部通过，含离线导出/音画/静音/延迟、阶段2基础、阶段3点击和G1指针/贴纸/守护协议，含实际fresh helper handshake，无skip。
- 1208时间轴断言、64呈现器断言、81控件XAML接线及设置事务、图标读取通过。已查看main-offscreen.png与settings-offscreen.png，未见新增基础布局错误；这些仅是离屏布局图，不证明真实媒体播放与桌面流畅度。
- 默认go vet退出1，保留既有8条Win32 unsafe.Pointer告警；go vet -unsafeptr=false通过。没有新增诊断类型或掩盖默认vet失败。

## 执行记录与限制

- 独立测试脚本最初出现PowerShell参数展开/数组嵌套问题，未执行对应Go测试；修正后重新执行明确白名单通过。CLI复跑也发现缓存旧坏旁路污染legacy夹具，改成每轮独立目录后重新通过。这些是测试脚本问题，不记成产品失败或产品通过证据。
- 新增独立overlay只在Go -overlay虚拟文件映射中加入测试，不改正式源码。没有提交、merge、push、正式替换、打包或自动启动手测包。
- 未执行真实F2和混合DPI、真实录制/音频、真实WPF播放/全屏、成片视觉与剪贴板；按当前授权留给后续整合包人工验收。
- 阶段5需要重新验证实际动态scale/crop成片像素、剪辑源时间映射、倍速/音画、静态crop/输出参数及旧无旁路导出；本报告没有提前声称阶段5通过。
