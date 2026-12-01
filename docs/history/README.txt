ClipRec v0.2 — Windows native popup editor (experimental)
=======================================================
Windows 10 22H2 / Windows 11, x64

WHAT CHANGED
- No browser, no local HTTP server, no authentication token.
- Native WPF desktop popup about 760 x 562 px.
- Video preview + a single timeline, split, delete, trim by time, undo/redo.
- Copy completed MP4 to Windows clipboard or save to Videos\ClipRec.

START
1. Extract ALL files to a folder, then double-click Start-ClipRec.cmd.
2. On first run it will offer to install FFmpeg from gyan.dev.
   Or provide ffmpeg.exe + ffprobe.exe next to ClipRec.exe, or in tools\.
3. Click "框选录制" in the launcher, drag to select a screen region, then click "开始录制" in the mini toolbar. Esc or right-click cancels selection; an undersized selection returns to the launcher.
4. To include audio, first use the tray menu > 录音设置 and select available inputs. Finish with Ctrl+Alt+S (or the red toolbar stop button).
5. A small native editor opens automatically. No browser is involved.
6. Press S to split; choose a segment and press Delete. Ctrl+Z undoes.
7. To trim precisely, choose a segment and edit 起 and 止 values (seconds), click 裁剪.
8. Click 复制视频 to copy an MP4 file object to Windows clipboard; or 保存 MP4.

PREVIEW WITHOUT RECORDING
Double-click Preview-Native.cmd. This opens the native editor with demo.mp4.
The demo preview works even if FFmpeg is not installed. Export requires FFmpeg.

SHORTCUTS
Space+A: start screen-region selection
Ctrl+Alt+S: stop recording
S: split at current playhead in editor
Delete: delete selected segment
Ctrl+Z / Ctrl+Y: undo / redo
Space: play / pause

FILES
Recordings: %LOCALAPPDATA% or user cache\ClipRec\Recordings
Exports: D:\downloads\ClipRec
Recording errors: recording folder\last-recording.log
FFmpeg install script: Install-FFmpeg.ps1

KNOWN LIMITATIONS
- Audio input is configured from the ClipRec tray menu. Microphone and a system loopback input can be chosen separately; system audio requires an available Stereo Mix or virtual audio input device.
- After selecting a capture area, drag its edges to resize it before recording.
- Recordings use FFmpeg gdigrab CPU software encoding (30 fps target).
- Multimonitor, DPI, HDR, protected video capture not fully tested.
- Native editor uses built-in Windows PowerShell 5.1 + WPF and EditorLayout.xaml; Windows Media codecs required. AudioSettings.ps1 is required for recording-device settings.
- Split cuts are frame-accurate at export (re-encode); preview may skip at slight frame boundaries.
- Clipboard file paste support depends on target application.
- Real Windows runtime tests are still required. The EXE was cross-compiled from Linux.

This tool never uploads recordings. Exported video is not deleted immediately
because the Clipboard references an actual MP4 file path.

Developer source is in src/. Build: GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui" -o ClipRec.exe .
