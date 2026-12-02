# 阶段2独立测试记录（首轮）

- 只在 independent-test 缓存目录写证据；没有修改正式源码。
- 创建缓存 EXE，仅执行未布防 --cursor-guard 子进程握手及 --foundation-probe 缺参错误分支；没有正常启动 ClipRec 或执行 probe 有参入口。
- 逐项预审后排除 TestSelectionCancelWithoutFocus、TestLauncherAndSelectionDismissal，原因是它们直接创建桌面窗口。
- 其余43项顶层测试通过，含12项Foundation；没有跳过，媒体测试使用项目FFmpeg9.0.2/ffprobe，实际lavfi输入。
- CGO_ENABLED=0、GOPROXY/GOSUMDB=off、GOTOOLCHAIN=local；没有下载依赖。
- 默认go vet报告7条unsafe.Pointer警告，其中recording_input_windows.go 212/222为新增回调Win32数据指针转换，其余5条在已有源码/测试。go vet -unsafeptr=false ./...通过，不能称默认vet完全通过。
- 阶段1冻结5文件一致；core.go SHA256为648EFFC71858D1BDACEAAD90D3562BFFDA2DBD52D7FAC80962B7642F90850D19，Git blob与HEAD一致。
- 首轮运行期间主控修改windows_windows.go和recording_probe_windows.go，首轮结果只对应编译时快照；待稳定版本复验。

## 四项重点覆盖

1. 并发重复停止：5个goroutine同时Close，断言固定线程和卸钩/恢复顺序，清空active observer，再次会话无旧事件。尚未覆盖PostThreadMessage失败、2秒超时和卸钩失败。
2. 部分安装回滚：鼠标成功、键盘失败，断言卸鼠标钩子及恢复DPI、清空active observer；另有DPI失败/GetMessage失败可见性。
3. 整数PTS：1.764567890123456e15级epoch整数保精度；拒绝音频、tsfixup、NOPTS、仅浮点时间；另有本机lavfi真实debug_ts→编码首帧→ffprobe→解码颜色转换。
4. 墙钟跳变：注入20ms偏移后映射拒绝且后续正常采样不自动恢复；这是注入算术验证，并非修改系统时间或实际QPC漂移测量。

## 未执行和证明边界

- 不运行真实hooks、不创建窗口、不抓屏、不模拟输入、不启动/激活用户应用。
- 实际混合DPI（现有scale循环并未改变物理输入）、真实gdigrab、DWM/透明浮层、真实首帧误差、G1操作兼容性仍须用户手测。
- CGO关闭，未运行-race；并发用例通过不代表竞态检测通过。

## 最终稳定版本复验

最终缓存重新编译通过；43项非桌面白名单再次全部通过、无跳过，其中Foundation12项。该轮白名单沿用初次生成列表，因此新增第13项TestFoundationFirstPacketCannotBeReplacedByLaterEvidence另行定向运行通过：确认首个输入包/编码帧NOPTS时拒绝后续证据替代。两轮合计44项唯一顶层测试、Foundation13项全部通过。

最终复验前后24个Go文件SHA256均未变化，定向补测结束再次核对仍一致。源码对应source-final-before.json；最终构建EXE SHA256为27586E6684237E002941A2D5CCBA6DBB788298CC2FD90C1B5BFD675BC81C6859。阶段1冻结5文件、core.go保持一致。

默认vet仍有7条unsafe.Pointer告警；-unsafeptr=false全包通过。上述运行未安装真实钩子、未创建桌面窗口、未抓屏或模拟输入，未实际运行foundation-probe有参入口。

## terminal-final：活动队列保护修正后终版

本节及terminal-final-*文件为最新有效证据，取代上节旧构建哈希。独立确认n.bus赋值位于CAS成功之后，重复启动拒绝且活动bus不变断言已加入既有并发停止用例。

- 重新缓存编译通过；一次完整非桌面白名单44项顶层测试通过（Foundation13项），无跳过，含首包NOPTS拒绝后包替代用例。
- 验证前后24个Go文件哈希无变化；阶段1冻结5文件一致；core.go对HEAD无差异。
- 默认vet仍7条unsafe.Pointer告警；-unsafeptr=false全包通过。
- terminal EXE SHA256：3A875AE8D129F4199158581EC367F907F37BF94F53FDD91111824A2717104086。
- 最终结果terminal-final-result.json；源码哈希terminal-final-source-before.json及terminal-final-source-after-check.json；测试terminal-final-go-test.log。
- 未运行任何真实钩子、桌面窗口、抓屏或模拟输入；两项窗口测试继续明确排除。
