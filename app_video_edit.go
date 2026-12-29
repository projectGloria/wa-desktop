package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"wa-desktop/internal/media"
)

// handleVideoEdit trims, rotates, crops, or mutes an uploaded video using ffmpeg and returns an MP4.
// Returns 501 Not Implemented when ffmpeg is not installed so the frontend can use its browser fallback.
func (a *App) handleVideoEdit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		http.Error(w, "ffmpeg not installed", http.StatusNotImplemented)
		return
	}

	q := r.URL.Query()
	startSec, _ := strconv.ParseFloat(q.Get("start"), 64)
	endSec, _ := strconv.ParseFloat(q.Get("end"), 64)
	rotateDeg, _ := strconv.Atoi(q.Get("rotate"))
	cropMode := q.Get("crop")
	mute := q.Get("mute") == "1"

	if startSec < 0 {
		startSec = 0
	}
	rotateDeg = ((rotateDeg % 360) + 360) % 360
	if rotateDeg != 0 && rotateDeg != 90 && rotateDeg != 180 && rotateDeg != 270 {
		rotateDeg = 0
	}

	inFile, err := os.CreateTemp("", "wa-vedit-in-*")
	if err != nil {
		http.Error(w, "failed to create temp file", http.StatusInternalServerError)
		return
	}
	inPath := inFile.Name()
	defer os.Remove(inPath)

	n, err := io.Copy(inFile, http.MaxBytesReader(w, r.Body, media.MaxUploadBytes))
	closeErr := inFile.Close()
	if err != nil || closeErr != nil || n == 0 {
		http.Error(w, "could not read video (maximum 64 MB)", http.StatusBadRequest)
		return
	}

	outFile, err := os.CreateTemp("", "wa-vedit-out-*.mp4")
	if err != nil {
		http.Error(w, "failed to create output file", http.StatusInternalServerError)
		return
	}
	outPath := outFile.Name()
	_ = outFile.Close()
	defer os.Remove(outPath)

	args := []string{"-y", "-hide_banner", "-loglevel", "error"}
	if startSec > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", startSec))
	}
	args = append(args, "-i", inPath)
	if endSec > startSec && endSec > 0 {
		args = append(args, "-t", fmt.Sprintf("%.3f", endSec-startSec))
	}

	var filters []string
	switch rotateDeg {
	case 90:
		filters = append(filters, "transpose=1")
	case 180:
		filters = append(filters, "transpose=1,transpose=1")
	case 270:
		filters = append(filters, "transpose=2")
	}
	switch cropMode {
	case "9:16":
		filters = append(filters, "crop='min(iw,ih*9/16)':'min(ih,iw*16/9)'")
	case "4:5":
		filters = append(filters, "crop='min(iw,ih*4/5)':'min(ih,iw*5/4)'")
	case "1:1":
		filters = append(filters, "crop='min(iw,ih)':'min(iw,ih)'")
	case "16:9":
		filters = append(filters, "crop='min(iw,ih*16/9)':'min(ih,iw*9/16)'")
	}
	// Ensure even dimensions required by yuv420p/libx264 without adding any padding/bars.
	filters = append(filters, "scale=trunc(iw/2)*2:trunc(ih/2)*2")
	args = append(args, "-vf", strings.Join(filters, ","))

	args = append(args,
		"-c:v", "libx264",
		"-preset", "fast",
		"-crf", "23",
		"-pix_fmt", "yuv420p",
		"-movflags", "+faststart",
	)
	if mute {
		args = append(args, "-an")
	} else {
		args = append(args, "-c:a", "aac", "-b:a", "128k")
	}
	args = append(args, outPath)

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(output))
		if msg == "" {
			msg = err.Error()
		}
		http.Error(w, "video editing failed: "+msg, http.StatusUnprocessableEntity)
		return
	}

	edited, err := os.Open(outPath)
	if err != nil {
		http.Error(w, "could not read edited video", http.StatusInternalServerError)
		return
	}
	defer edited.Close()
	info, err := edited.Stat()
	if err != nil || info.Size() == 0 {
		http.Error(w, "edited video is empty", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.Copy(w, edited)
}
