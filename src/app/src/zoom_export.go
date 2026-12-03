package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func zoomExportNumber(value float64) string {
	return strconv.FormatFloat(value, 'g', 17, 64)
}

func zoomExportPolynomial(coefficients [4]float64, origin float64) string {
	dt := "(t-(" + zoomExportNumber(origin) + "))"
	return "(((" + zoomExportNumber(coefficients[3]) + "*" + dt + "+(" + zoomExportNumber(coefficients[2]) + "))*" + dt + "+(" + zoomExportNumber(coefficients[1]) + "))*" + dt + "+(" + zoomExportNumber(coefficients[0]) + "))"
}

func zoomExportTree(phases []ZoomPhase, axis int) string {
	if len(phases) == 1 {
		coefficients := phases[0].S
		if axis == 1 {
			coefficients = phases[0].TX
		} else if axis == 2 {
			coefficients = phases[0].TY
		}
		return zoomExportPolynomial(coefficients, phases[0].Origin)
	}
	middle := len(phases) / 2
	return "if(lt(t," + zoomExportNumber(phases[middle-1].End) + ")," + zoomExportTree(phases[:middle], axis) + "," + zoomExportTree(phases[middle:], axis) + ")"
}

func validateZoomExportProgram(program ZoomProgram) error {
	if program.Version != ZoomSidecarVersion {
		return errors.New("不支持的放大模型版本")
	}
	if err := validateZoomSpec(program.Spec); err != nil {
		return err
	}
	if program.Width < 1 || program.Height < 1 || program.Width > 65536 || program.Height > 65536 || !finiteZoom(program.Duration) || program.Duration <= 0 || len(program.Phases) > program.Spec.MaxEvents*2+1 {
		return errors.New("放大模型尺寸、时长或分段数量无效")
	}
	end := 0.0
	for _, phase := range program.Phases {
		if !finiteZoom(phase.Start) || !finiteZoom(phase.End) || !finiteZoom(phase.Origin) || phase.Start != end || phase.End <= phase.Start || phase.End > program.Duration || phase.Origin > phase.Start || phase.Origin < 0 {
			return errors.New("放大模型时间分段无效")
		}
		for _, coefficients := range [][4]float64{phase.S, phase.TX, phase.TY} {
			for _, value := range coefficients {
				if !finiteZoom(value) {
					return errors.New("放大模型包含非有限数值")
				}
			}
		}
		end = phase.End
	}
	if len(program.Phases) > 0 && end != program.Duration {
		return errors.New("放大模型未覆盖原片时间")
	}
	return nil
}

// Expressions use source-frame t. Pruning only removes unreachable phases;
// the original polynomial origin and coefficients are never rebased to a cut.
func zoomExportAxes(program ZoomProgram, segment Segment) ([3]string, error) {
	var axes [3]string
	if err := validateZoomExportProgram(program); err != nil {
		return axes, err
	}
	var phases []ZoomPhase
	for _, phase := range program.Phases {
		if phase.End > segment.Start && phase.Start < segment.End {
			phases = append(phases, phase)
		}
	}
	if len(phases) == 0 {
		return [3]string{"1", "0", "0"}, nil
	}
	for axis := range axes {
		identity := "0"
		if axis == 0 {
			identity = "1"
		}
		axes[axis] = "if(lt(t,0)," + identity + ",if(gt(t," + zoomExportNumber(program.Duration) + ")," + identity + "," + zoomExportTree(phases, axis) + "))"
	}
	return axes, nil
}

// The four expressions also support offline AVExpr conformance tests.
// AVExpr st/ld registers are local to each compiled expression.
func zoomExportViewportExpressions(program ZoomProgram, segment Segment) ([4]string, error) {
	var expressions [4]string
	axes, err := zoomExportAxes(program, segment)
	if err != nil {
		return expressions, err
	}
	threshold := zoomExportNumber(1 + program.Spec.Epsilon)
	quantum := strconv.Itoa(program.Spec.DimensionQuantum)
	for axis, size := range []int{program.Width, program.Height} {
		dimension := strconv.Itoa(size)
		scaled := quantum + "*ceil(" + dimension + "*ld(0)/" + quantum + ")"
		expressions[axis] = "st(0," + axes[0] + ");if(lte(ld(0)," + threshold + ")," + dimension + "," + scaled + ")"
		expressions[axis+2] = "st(0," + axes[0] + ");st(1," + axes[axis+1] + ");if(lte(ld(0)," + threshold + "),0,floor((" + scaled + "-" + dimension + ")*clip(-ld(1)/(ld(0)-1),0,1)+0.5))"
	}
	return expressions, nil
}

func zoomExportFilter(program *ZoomProgram, segment Segment) (string, error) {
	if program == nil || len(program.Phases) == 0 {
		return "", nil
	}
	expressions, err := zoomExportViewportExpressions(*program, segment)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("scale=w='%s':h='%s':eval=frame,crop=w=%d:h=%d:x='%s':y='%s':exact=1,setsar=1", expressions[0], expressions[1], program.Width, program.Height, expressions[2], expressions[3]), nil
}

// WSOLA needs finite trailing input to preserve real audio near the final cut.
// This audio lookahead is independent of the zoom transition policy.
const exportTempoLookaheadSeconds = .25

// Keep source-boundary classification and prefix offsets in the same integer
// timebase. Q=1e7 also preserves the one-microsecond encoder precision at .75x.
const exportTimelineTicksPerSecond int64 = 10000000

const exportMaxExactTimelineTicks int64 = 1<<53 - 1

func exportLogicalDuration(segments []Segment, speed float64) (float64, error) {
	if err := validateSegments(segments, 0); err != nil {
		return 0, err
	}
	if !finiteZoom(speed) || speed < .5 || speed > 2 {
		return 0, errors.New("导出倍速无效")
	}
	total := 0.0
	exactTick := func(seconds float64) bool {
		ticks := math.Round(seconds * float64(exportTimelineTicksPerSecond))
		return finiteZoom(ticks) && math.Abs(ticks) <= float64(exportMaxExactTimelineTicks)
	}
	for _, segment := range segments {
		if !exactTick(segment.Start) || !exactTick(segment.End) || !exactTick(total-segment.Start) {
			return 0, errors.New("导出时间超出精确整数时间基范围")
		}
		total += segment.End - segment.Start
		if !exactTick(total) {
			return 0, errors.New("导出总时长超出精确整数时间基范围")
		}
	}
	if !finiteZoom(total) {
		return 0, errors.New("导出总时长无效")
	}
	return total / speed, nil
}

func exportSegmentSelector(segments []Segment) string {
	if len(segments) == 1 {
		return "(gte(t," + zoomExportNumber(segments[0].Start) + ")*lt(t," + zoomExportNumber(segments[0].End) + "))"
	}
	middle := len(segments) / 2
	return "(" + exportSegmentSelector(segments[:middle]) + "+" + exportSegmentSelector(segments[middle:]) + ")"
}

func exportSegmentOffset(segments []Segment, prefix float64) string {
	if len(segments) == 1 {
		return strconv.FormatInt(int64(math.Round((prefix-segments[0].Start)*float64(exportTimelineTicksPerSecond))), 10)
	}
	middle := len(segments) / 2
	rightPrefix := prefix
	for _, segment := range segments[:middle] {
		rightPrefix += segment.End - segment.Start
	}
	key := strconv.FormatInt(int64(math.Round(segments[middle].Start*float64(exportTimelineTicksPerSecond))), 10)
	return "if(lt(PTS," + key + ")," + exportSegmentOffset(segments[:middle], prefix) + "," + exportSegmentOffset(segments[middle:], rightPrefix) + ")"
}

func exportPacketDurationFilter(duration float64) string {
	// setts's default ts=TS does not preserve both PTS and DTS for B frames.
	return "setts=pts=PTS:dts=DTS:duration='min(DURATION,max(1,ceil(" + zoomExportNumber(duration) + "/TB)-PTS))'"
}

func buildExportFilterGraph(segments []Segment, speed float64, height, fps int, audio bool, crop *CropRect, zoom *ZoomProgram, gains ...float64) (string, error) {
	gain := 1.0
	if len(gains) > 1 {
		return "", errors.New("只能指定一个音量倍率")
	}
	if len(gains) == 1 {
		gain = gains[0]
	}
	if _, err := exportAudioGain(&gain); err != nil {
		return "", err
	}
	duration, err := exportLogicalDuration(segments, speed)
	if err != nil {
		return "", err
	}
	zoomFilter, err := zoomExportFilter(zoom, Segment{segments[0].Start, segments[len(segments)-1].End})
	if err != nil {
		return "", err
	}
	chain := "[0:v]trim=start=" + zoomExportNumber(segments[0].Start) + ":end=" + zoomExportNumber(segments[len(segments)-1].End) + ",select='" + exportSegmentSelector(segments) + "'"
	if zoomFilter != "" {
		chain += "," + zoomFilter
	}
	// Only the first output frame is advanced to zero. Later source-frame
	// residuals stay in the shared logical timeline rather than accumulating
	// one rounding error at every independently concatenated video segment.
	chain += ",settb=1/" + strconv.FormatInt(exportTimelineTicksPerSecond, 10) + ",setpts='if(eq(N,0),0,(PTS+(" + exportSegmentOffset(segments, 0) + "))/" + zoomExportNumber(speed) + ")'"
	post := []string{}
	if crop != nil {
		post = append(post, fmt.Sprintf("crop=w='max(2,trunc(iw*%.8f/2)*2)':h='max(2,trunc(ih*%.8f/2)*2)':x='min(iw-ow,trunc(iw*%.8f/2)*2)':y='min(ih-oh,trunc(ih*%.8f/2)*2)'", crop.W, crop.H, crop.X, crop.Y))
	}
	if height > 0 {
		post = append(post, fmt.Sprintf("scale=-2:%d", height))
	}
	if fps > 0 {
		post = append(post, fmt.Sprintf("fps=%d", fps))
	}
	if len(post) > 0 {
		chain += "," + strings.Join(post, ",")
	}
	// fps may synthesize a final frame using the source frame's EOF duration.
	// Remove presentation timestamps outside the half-open edited interval;
	// the packet BSF then clips the remaining frame's duration only.
	chain += ",trim=end=" + zoomExportNumber(duration)
	filters := []string{chain + "[outv]"}
	if audio {
		var audioParts []string
		for i, segment := range segments {
			tag := fmt.Sprintf("a%d", i)
			filters = append(filters, "[0:a:0]aresample=async=1:first_pts=0,apad,atrim=start="+zoomExportNumber(segment.Start)+":end="+zoomExportNumber(segment.End)+",asetpts=PTS-STARTPTS["+tag+"]")
			audioParts = append(audioParts, "["+tag+"]")
		}
		audioChain := strings.Join(audioParts, "")
		if len(audioParts) > 1 {
			audioChain += fmt.Sprintf("concat=n=%d:v=0:a=1", len(audioParts))
		} else {
			audioChain += "anull"
		}
		if speed != 1 {
			audioChain += ",apad=pad_dur=" + zoomExportNumber(exportTempoLookaheadSeconds) + ",atempo=" + zoomExportNumber(speed)
		}
		if gain != 1 {
			audioChain += "," + audioGainVolumeFilter(gain)
			if gain > 1 {
				// latency compensation can shift frame PTS. Rebase by samples so
				// the final duration trim cannot retain extra silence at 2x.
				audioChain += ",alimiter=limit=0.891250938:level=false:latency=true,asetpts=N/SR/TB"
			}
		}
		filters = append(filters, audioChain+",apad,atrim=duration="+zoomExportNumber(duration)+"[outa]")
	}
	return strings.Join(filters, ";"), nil
}

func writeExportFilterGraph(output, graph string) (string, error) {
	file, err := os.CreateTemp(filepath.Dir(output), ".cliprec-filter-*.txt")
	if err != nil {
		return "", fmt.Errorf("无法创建导出滤镜文件：%w", err)
	}
	path := file.Name()
	_, writeErr := file.WriteString(graph) // Go strings are UTF-8; no BOM.
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("无法保存导出滤镜文件：%w", err)
	}
	return path, nil
}

func writeZoomExportWarning(jobPath, warning string) error {
	path := jobPath + ".warning.txt"
	if warning != "" {
		if err := os.WriteFile(path, []byte(warning), 0600); err != nil {
			return fmt.Errorf("无法保存放大效果停用提示，已停止导出：%w", err)
		}
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("无法清理上次导出提示，已停止导出：%w", err)
	}
	return nil
}
