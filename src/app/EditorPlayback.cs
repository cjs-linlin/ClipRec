using System;
using System.Diagnostics;
using System.Globalization;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;

public sealed class ClipRecSeekEventArgs : EventArgs {
    public double Seconds { get; private set; }
    public ClipRecSeekEventArgs(double seconds) { Seconds = seconds; }
}

// Presentation only: playback commands and editing remain in NativeEditor.ps1.
public sealed class ClipRecPlaybackPresenter : IDisposable {
    readonly MediaElement media;
    readonly Slider seek;
    readonly FrameworkElement seekHost, seekTrack;
    readonly TranslateTransform seekThumb;
    readonly TextBlock clock, totalClock;
    TranslateTransform playhead;
    TextBlock headClock;
    double[] starts = new double[0], ends = new double[0], offsets = new double[0];
    double[] layoutStarts = new double[0], durations = new double[0], lefts = new double[0], widths = new double[0];
    double total, playbackRate = 1.0, editedSeconds, lastWidth = -1, lastRaw = double.NaN;
    long lastSecond = -1, lastFrameTick, lastRawTick, renderTicks, activeTicks, startedTick;
    TimeSpan lastRenderingTime = TimeSpan.MinValue;
    bool pointerDown, dragging, disposed, pendingSeek;
    double pendingSource;
    ClipRecZoomModel zoom;
    FrameworkElement zoomCanvas;
    MatrixTransform zoomTransform = new MatrixTransform();
    RectangleGeometry zoomClip = new RectangleGeometry();
    public bool HasZoom { get { return zoom != null && zoom.HasZoom; } }
    public void SetZoom(ClipRecZoomModel model, FrameworkElement canvas) {
        zoom=model; zoomCanvas=canvas;
        media.RenderTransform=zoomTransform;
        canvas.Clip=zoomClip;
        UpdateZoom(media.Position.TotalSeconds);
    }
    public void UpdateZoom(double source) {
        if(zoomCanvas==null) return;
        double width=media.NaturalVideoWidth,height=media.NaturalVideoHeight;
        if(width<=0 || height<=0) { width=zoom==null?0:zoom.Width; height=zoom==null?0:zoom.Height; }
        if(width<=0 || height<=0) return;
        double fit=Math.Min(zoomCanvas.ActualWidth/width,zoomCanvas.ActualHeight/height);
        double w=width*fit,h=height*fit,x=(zoomCanvas.ActualWidth-w)/2,y=(zoomCanvas.ActualHeight-h)/2;
        zoomClip.Rect=new Rect(x,y,w,h);
        Matrix m=zoom==null?Matrix.Identity:zoom.Evaluate(source);
        zoomTransform.Matrix=new Matrix(m.M11,0,0,m.M22,x*(1-m.M11)+m.OffsetX*w,y*(1-m.M22)+m.OffsetY*h);
    }
    long pendingDeadline;
    public bool IsRunning { get; private set; }
    public bool IsUpdatingPosition { get; private set; }
    public bool IsUserInteracting { get { return pointerDown || dragging; } }
    public long FrameCount { get; private set; }
    public long RawPositionChanges { get; private set; }
    public long TextUpdates { get; private set; }
    public long UserSeekRequests { get; private set; }
    public double MaxFrameGapMilliseconds { get; private set; }
    public double MaxUpdateMilliseconds { get; private set; }
    public double MaxRawStaleMilliseconds { get; private set; }
    public double MeanUpdateMilliseconds { get { return FrameCount == 0 ? 0 : renderTicks * 1000.0 / Stopwatch.Frequency / FrameCount; } }
    public double DisplaySeconds { get; private set; }
    public bool HasPendingSeek { get { return pendingSeek; } }
    public double ActiveSeconds { get { return (activeTicks + (IsRunning ? Stopwatch.GetTimestamp() - startedTick : 0)) / (double)Stopwatch.Frequency; } }
    public string LastError { get; private set; }
    public event EventHandler<ClipRecSeekEventArgs> UserSeekRequested;

    public ClipRecPlaybackPresenter(MediaElement media, Slider seek, FrameworkElement seekHost,
        FrameworkElement seekTrack, TranslateTransform seekThumb, TextBlock clock, TextBlock totalClock) {
        this.media = media; this.seek = seek; this.seekHost = seekHost;
        this.seekTrack = seekTrack; this.seekThumb = seekThumb;
        this.clock = clock; this.totalClock = totalClock;
        seek.ValueChanged += OnSeekChanged;
        seek.AddHandler(Thumb.DragStartedEvent, new DragStartedEventHandler(OnDragStarted), true);
        seek.AddHandler(Thumb.DragCompletedEvent, new DragCompletedEventHandler(OnDragCompleted), true);
        seek.AddHandler(UIElement.PreviewMouseLeftButtonDownEvent, new MouseButtonEventHandler(OnPointerDown), true);
        seek.AddHandler(UIElement.PreviewMouseLeftButtonUpEvent, new MouseButtonEventHandler(OnPointerUp), true);
        seek.LostMouseCapture += OnCaptureLost;
        seekHost.SizeChanged += OnHostSizeChanged;
    }

    public void SetSegments(double[] sourceStarts, double[] sourceEnds, double[] editOffsets, double totalSeconds) {
        if (sourceStarts.Length != sourceEnds.Length || sourceStarts.Length != editOffsets.Length)
            throw new ArgumentException("Timeline map length mismatch.");
        if (!Finite(totalSeconds) || totalSeconds < 0) throw new ArgumentException("Invalid timeline duration.");
        for (int i = 0; i < sourceStarts.Length; i++) {
            if (!Finite(sourceStarts[i]) || !Finite(sourceEnds[i]) || !Finite(editOffsets[i]) || sourceStarts[i] < 0 || editOffsets[i] < 0 || sourceEnds[i] <= sourceStarts[i] ||
                (i > 0 && sourceStarts[i] < sourceEnds[i - 1] - 0.000001))
                throw new ArgumentException("Invalid source timeline map.");
        }
        starts = (double[])sourceStarts.Clone(); ends = (double[])sourceEnds.Clone(); offsets = (double[])editOffsets.Clone();
        total = Math.Max(0.0, totalSeconds);
        IsUpdatingPosition = true;
        try { seek.Maximum = Math.Max(total, 0.1); } finally { IsUpdatingPosition = false; }
        totalClock.Text = "/ " + FormatTime(total / playbackRate);
        lastSecond = -1;
    }

    public void SetPlaybackRate(double rate) {
        if (!Finite(rate) || rate <= 0) throw new ArgumentException("Invalid playback rate.");
        if (playbackRate == rate) return;
        playbackRate = rate;
        totalClock.Text = "/ " + FormatTime(total / playbackRate);
        lastSecond = -1;
        DrawEdited(editedSeconds, false);
    }

    public void SetLayout(double[] editStarts, double[] editDurations, double[] clipLefts, double[] clipWidths,
        TranslateTransform head, TextBlock label) {
        if (editStarts.Length != editDurations.Length || editStarts.Length != clipLefts.Length || editStarts.Length != clipWidths.Length)
            throw new ArgumentException("Timeline layout length mismatch.");
        for (int i = 0; i < editStarts.Length; i++)
            if (!Finite(editStarts[i]) || !Finite(editDurations[i]) || !Finite(clipLefts[i]) || !Finite(clipWidths[i]) || editDurations[i] <= 0 || clipWidths[i] <= 0)
                throw new ArgumentException("Invalid timeline layout.");
        layoutStarts = (double[])editStarts.Clone(); durations = (double[])editDurations.Clone();
        lefts = (double[])clipLefts.Clone(); widths = (double[])clipWidths.Clone();
        playhead = head; headClock = label; lastSecond = -1;
    }

    static int AtOrBefore(double[] values, double value) {
        int lo = 0, hi = values.Length - 1, found = -1;
        while (lo <= hi) { int mid = lo + (hi - lo) / 2; if (values[mid] <= value) { found = mid; lo = mid + 1; } else hi = mid - 1; }
        return found;
    }
    static bool Finite(double value) { return !double.IsNaN(value) && !double.IsInfinity(value); }
    public double SourceToEdit(double source) {
        int i = AtOrBefore(starts, source);
        return i < 0 ? 0 : offsets[i] + Math.Max(0.0, Math.Min(source - starts[i], ends[i] - starts[i]));
    }
    public double EditToX(double edited) {
        int i = AtOrBefore(layoutStarts, edited);
        if (i < 0) return 0;
        return lefts[i] + Math.Max(0.0, Math.Min(edited - layoutStarts[i], durations[i])) / durations[i] * widths[i];
    }
    public int GetPlaybackBoundary(double source, out double target) {
        target = 0;
        // The media clock may still report the old position during an async seek.
        if (pendingSeek || IsUserInteracting) return 0;
        for (int i = 0; i < starts.Length; i++) {
            if (source < starts[i] - 0.02) { target = starts[i]; return 1; }
            if (source >= starts[i] - 0.02 && source < ends[i] - 0.05) return 0;
            if (source >= ends[i] - 0.05 && (i == starts.Length - 1 || source < starts[i + 1])) {
                if (i == starts.Length - 1) return 2;
                target = starts[i + 1]; return 1;
            }
        }
        return starts.Length > 0 && source > ends[ends.Length - 1] ? 2 : 0;
    }
    static string FormatTime(double value) {
        long seconds = (long)Math.Floor(Math.Max(0.0, value));
        return (seconds / 60).ToString("00", CultureInfo.InvariantCulture) + ":" + (seconds % 60).ToString("00", CultureInfo.InvariantCulture);
    }
    public void NotifySeek(double source) {
        UpdateZoom(source);
        pendingSeek = true; pendingSource = source;
        pendingDeadline = Stopwatch.GetTimestamp() + Stopwatch.Frequency / 2;
        if (starts.Length > 0) DrawEdited(IsUserInteracting ? seek.Value : SourceToEdit(source), !IsUserInteracting);
    }
    public void CancelPendingSeek() { pendingSeek = false; }
    public void UpdateSource(double source) {
        if (disposed || starts.Length == 0 || double.IsNaN(source) || double.IsInfinity(source)) return;
        if (IsUserInteracting) { DrawEdited(seek.Value, false); return; }
        if (pendingSeek) {
            if (Math.Abs(source - pendingSource) <= 0.08 || Stopwatch.GetTimestamp() >= pendingDeadline) pendingSeek = false;
            else source = pendingSource;
        }
        UpdateZoom(source);
        DrawEdited(SourceToEdit(source), true);
    }
    void DrawEdited(double value, bool updateInput) {
        double edited = Math.Max(0.0, Math.Min(total, value));
        // Keep source/edit geometry unscaled; only the visible clock uses output time.
        editedSeconds = edited;
        DisplaySeconds = edited / playbackRate;
        double width = Math.Max(0.0, seekHost.ActualWidth - 9.0);
        if (Math.Abs(lastWidth - width) > 0.001) { seekTrack.Width = width; lastWidth = width; }
        seekThumb.X = total > 0 ? edited / total * width : 0;
        if (playhead != null) playhead.X = EditToX(edited);
        if (updateInput && seek.Value != edited) {
            IsUpdatingPosition = true;
            try { seek.Value = edited; } finally { IsUpdatingPosition = false; }
        }
        long second = (long)Math.Floor(DisplaySeconds);
        if (lastSecond != second) {
            string text = FormatTime(DisplaySeconds); clock.Text = text;
            if (headClock != null) headClock.Text = text;
            lastSecond = second; TextUpdates++;
        }
    }
    public void RenderFrame() {
        long tick = Stopwatch.GetTimestamp();
        double raw = media.Position.TotalSeconds;
        if (lastFrameTick != 0) MaxFrameGapMilliseconds = Math.Max(MaxFrameGapMilliseconds, (tick - lastFrameTick) * 1000.0 / Stopwatch.Frequency);
        lastFrameTick = tick;
        if (double.IsNaN(lastRaw) || Math.Abs(raw - lastRaw) > 0.0000001) { lastRaw = raw; lastRawTick = tick; RawPositionChanges++; }
        else MaxRawStaleMilliseconds = Math.Max(MaxRawStaleMilliseconds, (tick - lastRawTick) * 1000.0 / Stopwatch.Frequency);
        UpdateSource(raw); FrameCount++;
        long elapsed = Stopwatch.GetTimestamp() - tick; renderTicks += elapsed;
        MaxUpdateMilliseconds = Math.Max(MaxUpdateMilliseconds, elapsed * 1000.0 / Stopwatch.Frequency);
    }
    void OnRendering(object sender, EventArgs args) {
        RenderingEventArgs frame = args as RenderingEventArgs;
        if (frame != null) { if (frame.RenderingTime == lastRenderingTime) return; lastRenderingTime = frame.RenderingTime; }
        try { RenderFrame(); } catch (Exception error) { LastError = error.Message; Stop(); }
    }
    public void Start() {
        if (disposed || IsRunning || LastError != null) return;
        lastFrameTick = 0; lastRaw = double.NaN; lastRenderingTime = TimeSpan.MinValue;
        startedTick = Stopwatch.GetTimestamp();
        CompositionTarget.Rendering += OnRendering; IsRunning = true;
    }
    public void Stop() {
        if (!IsRunning) return;
        CompositionTarget.Rendering -= OnRendering; activeTicks += Stopwatch.GetTimestamp() - startedTick; IsRunning = false; lastFrameTick = 0;
    }
    void OnSeekChanged(object sender, RoutedPropertyChangedEventArgs<double> args) {
        if (IsUpdatingPosition || disposed) return;
        UserSeekRequests++;
        var handler = UserSeekRequested;
        if (handler != null) handler(this, new ClipRecSeekEventArgs(args.NewValue));
    }
    void OnDragStarted(object sender, DragStartedEventArgs args) { dragging = true; }
    void OnDragCompleted(object sender, DragCompletedEventArgs args) { dragging = false; pointerDown = false; }
    void OnPointerDown(object sender, MouseButtonEventArgs args) { pointerDown = true; }
    void OnPointerUp(object sender, MouseButtonEventArgs args) { pointerDown = false; }
    void OnCaptureLost(object sender, MouseEventArgs args) { if (!seek.IsMouseCaptureWithin) { pointerDown = false; dragging = false; } }
    void OnHostSizeChanged(object sender, SizeChangedEventArgs args) { if (!disposed) DrawEdited(editedSeconds, false); }
    public void Dispose() {
        if (disposed) return;
        Stop(); disposed = true; pendingSeek = false;
        seek.ValueChanged -= OnSeekChanged;
        seek.RemoveHandler(Thumb.DragStartedEvent, new DragStartedEventHandler(OnDragStarted));
        seek.RemoveHandler(Thumb.DragCompletedEvent, new DragCompletedEventHandler(OnDragCompleted));
        seek.RemoveHandler(UIElement.PreviewMouseLeftButtonDownEvent, new MouseButtonEventHandler(OnPointerDown));
        seek.RemoveHandler(UIElement.PreviewMouseLeftButtonUpEvent, new MouseButtonEventHandler(OnPointerUp));
        seek.LostMouseCapture -= OnCaptureLost; seekHost.SizeChanged -= OnHostSizeChanged; UserSeekRequested = null;
    }
}
