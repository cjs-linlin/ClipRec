# G3 阶段3独立测试报告

角色：独立测试者（此前独立分析B）；正式源码只读，证据只写本缓存目录。2026-12-01。源码冻结后独立执行，不引用开发者自检充作本报告实测结果。

## 执行边界与白名单

- 未运行普通App、真实hook安装、--foundation-probe、gdigrab、桌面抓屏、输入模拟、CUA或窗口控制。
- 总共58个顶层Go测试，精确白名单56个；明确排除创建真实窗口的 TestSelectionCancelWithoutFocus / TestLauncherAndSelectionDismissal。见 go-test-whitelist.json、side-effect-audit.md。
- 新 TestClickNativeTrampolineHonorsDownstreamAndDisarm 仅本进程NewCallback ABI调用和fake forward，无系统钩子链；fake renderer无HWND。
- GuardExecutableInheritedHandleHandshake 用新编译helper的 --cursor-guard 路径，armed事件不触发，不进入普通main、不改系统光标；该项实际通过，非跳过。
- Go 1.27.4（项目自带），windows/amd64，CGO_ENABLED=0，GOPROXY/GOSUMDB=off，GOTOOLCHAIN=local；离线Go缓存和TEMP全部在tests/.cache。PATH优先项目本地FFmpeg/ffprobe。未安装依赖。

## 实际结果

- 初步12项TestClick重复20轮：240个顶层通过，0失败。初次PowerShell原生参数误传导致测试进程未执行任何用例，修正引号后完整重跑；不计为产品失败或有效测试。
- 冻结版本编译及构建：退出0。最终白名单56/56通过，0失败、0跳过，见 final-go-whitelist.log / final-result.json。
- PowerShell 11/11通过：JSON、合并撤销、组合片段、裁切、时间轴点击、设置、行为、XAML联动、时间轴呈现、播放呈现、ICO/PE资源。播放呈现64断言、时间轴1208断言；HWND保持0、不启动编辑器ShowDialog/媒体作业。
- 光栅→PNG→FFmpeg编码→ffprobe/解码实测：单击/双击各30帧60fps，PTS、出现与淡出检查通过。click-artifacts/feedback-0.mp4 / feedback-1.mp4 / feedback-strip.png保留。独立查看strip：单击单圈、双击双圈更强，后续帧逐步扩大淡出，300ms为空。该证据不代表桌面透明浮层已被gdigrab抓入。
- 受保护6文件（EditorLayout.xaml、NativeEditor.ps1、EditorPlayback.cs、core.go、正式ClipRec.exe、ICO）前后完全等于frozen-hashes.json。
- 本次6个实现文件完全等于implementation-frozen.json；source-hashes-before/after记录的源码测试文件全体hash保持一致。未改正式源码、正式包；未提交/merge/push。

## 默认vet准确状态及指针分类

默认 go vet . 退出1，共8条 possible misuse of unsafe.Pointer。go vet -unsafeptr=false . 退出0。二者分别见 final-go-vet-default.log / final-go-vet-no-unsafeptr.log；不得表述为默认vet通过。

| 位置 | 类型与生命周期核查 |
| --- | --- |
| recording_input_windows.go:258、274 | 两个OS低级钩子结构；code>=0且data非零、owner匹配时同步复制到Go值，进入后续链前已完成复制，不保存原生指针。已有x64布局和fake trampoline实测。 |
| recording_overlay_windows.go:146 | G1钩子POINT同步读取，未逃逸；OS的HC_ACTION参数按MSLLHOOKSTRUCT提供POINT。现有无额外空值防御不等于已证空指针路径。 |
| windows_windows.go:220 | 旧键盘钩子同步读取KBDLLHOOKSTRUCT首uint32，不保留原始地址；无额外空值防御，同样未证OS契约内空指针路径。 |
| recording_overlay_windows.go:282 | CreateDIBSection原生内存，成功/非零后按本次width*height*4复制，删除bitmap前使用；不属于Go可移动对象地址。 |
| recording_native_windows_test.go:73 | 离屏DIB原生内存；固定布局/长度、GdiFlush后读取，defer复选原对象再删除。本轮实际离屏测试通过。 |
| windows_windows.go:1369 | GlobalAlloc(size)→GlobalLock非零，按同size构造slice，所有访问在GlobalUnlock前；未逃逸后续保存。 |
| recording_clicks_windows.go:131（新增） | 每槽96×96×4 DIB；create失败回滚，bitmap/bits/SelectObject成功后才paint。同一锁定owner线程GdiFlush后写；没有并发close，close先复选旧bitmap后删除DIB/DC并清零bits。最大6槽。未证越界或释放后使用；本轮未创建新浮层HWND，原生后端的实际行为仍待用户手测。 |

现有证据支持“8条可定位的原生互操作告警，未发现已证内存危险”；不支持“所有unsafe调用已经真实GUI验证”。DIB复用新增了固定长度校验、同步和同线程释放。DestroyWindow/DeleteObject/DeleteDC失败会报告；未把异常释放声称为保证成功。

## 仍需人工的项目

真实录屏点击穿透、强弱效果录入成片、混合DPI/负坐标屏、工具条无波纹、G1标注点击只放箭头且不透传、鼠标/手掌/取消/Esc、停止/早退/退出不残留、正式实例互斥提示，均未由本测试者运行或替代验收。阶段2事件计数空仍不构成输入验收。独立离线通过可支持交付手测包，不能写成已完成真实桌面验收。