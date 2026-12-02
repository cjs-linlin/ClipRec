package main

// Record independent, immediately decodable frames for the Windows media
// pipeline. Keep this shared by capture and its offline compatibility test.
func recordingVideoCompatibilityArgs() []string {
	return []string{"-c:v", "libx264", "-preset", "ultrafast", "-crf", "23", "-pix_fmt", "yuv420p", "-profile:v", "main", "-bf", "0", "-g", "30", "-keyint_min", "1", "-movflags", "+faststart"}
}
