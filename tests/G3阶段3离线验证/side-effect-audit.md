# 阶段3独立测试副作用白名单（预审）

只读正式源码；仅 independent-test、共享 Go 缓存及 TEMP 写入。测试编译不运行 main。所有测试无 TestMain/init 运行入口。

- core_test.go/editor_export_test.go：validate 或本地 fixture→FFmpeg→ffprobe/波形。仅 t.TempDir，不录屏，不访问麦克风/剪贴板。
- recording_clicks_test.go：纯状态/CPU像素；recording_clicks_media_windows_test.go：纯CPU光栅→PNG→本地FFmpeg→解码，无 gdigrab。
- recording_clicks_windows_test.go：本进程 NewCallback trampoline + fake forward；不安装hook、不进入系统链、不发送输入。fake renderer不创建HWND。manual profile只用t.TempDir。
- recording_foundation*_test.go：pure model、fake Win32 backend，仅读当前线程ID；媒体用 lavfi fixture，不调用真实诊断入口。
- recording_cursor_test.go/recording_tools_test.go/recording_pixels_test.go：fake cursor/纯逻辑/CPU像素，不替换或恢复实际系统光标。
- recording_native_windows_test.go：cleanup 使用零 cursor state，无真实hook/窗口句柄；toolbar仅内存 DC/DIB离屏渲染。
- recording_guard_windows_test.go：fake launcher/cursor + Win32 event handles。ExecutableInheritedHandleHandshake仅使用新编译helper的 --cursor-guard 参数，armed事件始终不触发，helper不创建窗口、不改光标；禁止普通main启动。
- window_layout_test.go：只放行两个barRect纯几何测试。
- 明确排除 TestSelectionCancelWithoutFocus / TestLauncherAndSelectionDismissal：会注册/创建真实窗口。
- PowerShell：只放行11个现有 test-*.ps1。XAML/presentation/timeline 在内存加载编辑器前移除 trap/ShowDialog，并断言 HWND=0；其余为 AST函数/模型/配置临时目录，icon以data-file方式读取PE资源，均不运行EXE入口。

最终运行使用完整明确名称正则，不运行 go test ./...。编译前后记录源文件hash及冻结6文件hash。默认vet与关闭unsafeptr结果分别保留，不将后者充作默认通过。