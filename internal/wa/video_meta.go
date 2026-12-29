package wa

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"time"
)

// VideoMeta holds display dimensions (after rotation), duration, and optional GIF playback / thumbnail.
type VideoMeta struct {
	Width       uint32
	Height      uint32
	Duration    uint32
	GifPlayback bool
	Thumbnail   []byte
}

// probeVideoMetadata extracts display width, height (accounting for rotation), and duration.
// It uses a fast pure-Go MP4 box parser first and falls back to ffprobe if available.
func probeVideoMetadata(ctx context.Context, path string) VideoMeta {
	if meta := probeMP4Metadata(path); meta.Width > 0 && meta.Height > 0 {
		return meta
	}
	if meta := probeWithFFprobe(ctx, path); meta.Width > 0 && meta.Height > 0 {
		return meta
	}
	return VideoMeta{}
}

// probeMP4Metadata reads moov -> mvhd/trak -> tkhd to get display dimensions (with rotation) and duration.
func probeMP4Metadata(path string) VideoMeta {
	f, err := os.Open(path)
	if err != nil {
		return VideoMeta{}
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil || info.Size() < 16 {
		return VideoMeta{}
	}
	var out VideoMeta
	scanMP4Boxes(f, 0, info.Size(), &out)
	return out
}

func scanMP4Boxes(r io.ReadSeeker, start, end int64, out *VideoMeta) {
	pos := start
	var hdr [16]byte
	for pos+8 <= end {
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return
		}
		if _, err := io.ReadFull(r, hdr[:8]); err != nil {
			return
		}
		size := int64(binary.BigEndian.Uint32(hdr[0:4]))
		boxType := string(hdr[4:8])
		headerLen := int64(8)
		if size == 1 {
			if pos+16 > end {
				return
			}
			if _, err := io.ReadFull(r, hdr[8:16]); err != nil {
				return
			}
			size = int64(binary.BigEndian.Uint64(hdr[8:16]))
			headerLen = 16
		} else if size == 0 {
			size = end - pos
		}
		if size < headerLen || pos+size > end {
			return
		}
		bodyStart := pos + headerLen
		bodyEnd := pos + size

		switch boxType {
		case "moov", "trak":
			scanMP4Boxes(r, bodyStart, bodyEnd, out)
		case "mvhd":
			parseMVHD(r, bodyStart, bodyEnd, out)
		case "tkhd":
			parseTKHD(r, bodyStart, bodyEnd, out)
		}
		pos = bodyEnd
	}
}

func parseMVHD(r io.ReadSeeker, start, end int64, out *VideoMeta) {
	if end-start < 24 {
		return
	}
	if _, err := r.Seek(start, io.SeekStart); err != nil {
		return
	}
	var buf [32]byte
	n := min(int64(len(buf)), end-start)
	if _, err := io.ReadFull(r, buf[:n]); err != nil {
		return
	}
	version := buf[0]
	var timescale uint32
	var duration uint64
	if version == 0 && n >= 20 {
		timescale = binary.BigEndian.Uint32(buf[12:16])
		duration = uint64(binary.BigEndian.Uint32(buf[16:20]))
	} else if version == 1 && n >= 32 {
		timescale = binary.BigEndian.Uint32(buf[20:24])
		duration = binary.BigEndian.Uint64(buf[24:32])
	}
	if timescale > 0 && duration > 0 && out.Duration == 0 {
		sec := uint32(math.Round(float64(duration) / float64(timescale)))
		if sec == 0 {
			sec = 1
		}
		out.Duration = sec
	}
}

func parseTKHD(r io.ReadSeeker, start, end int64, out *VideoMeta) {
	if end-start < 84 {
		return
	}
	if _, err := r.Seek(start, io.SeekStart); err != nil {
		return
	}
	var buf [96]byte
	n := min(int64(len(buf)), end-start)
	if _, err := io.ReadFull(r, buf[:n]); err != nil {
		return
	}
	version := buf[0]
	var matrixOff, dimOff int64
	if version == 0 {
		matrixOff = 40
		dimOff = 76
	} else if version == 1 {
		matrixOff = 52
		dimOff = 88
	} else {
		return
	}
	if n < dimOff+8 {
		return
	}
	// Fixed-point 16.16 width and height.
	w := binary.BigEndian.Uint32(buf[dimOff:dimOff+4]) >> 16
	h := binary.BigEndian.Uint32(buf[dimOff+4:dimOff+8]) >> 16
	if w == 0 || h == 0 {
		return
	}
	// Transformation matrix [a, b, u, c, d, v, tx, ty, w] in 16.16 fixed point.
	// A 90° or 270° rotation has a == 0, d == 0 and b != 0, c != 0.
	a := int32(binary.BigEndian.Uint32(buf[matrixOff : matrixOff+4]))
	b := int32(binary.BigEndian.Uint32(buf[matrixOff+4 : matrixOff+8]))
	c := int32(binary.BigEndian.Uint32(buf[matrixOff+12 : matrixOff+16]))
	d := int32(binary.BigEndian.Uint32(buf[matrixOff+16 : matrixOff+20]))
	if a == 0 && d == 0 && b != 0 && c != 0 {
		w, h = h, w
	}
	if out.Width == 0 || out.Height == 0 {
		out.Width = w
		out.Height = h
	}
}

func probeWithFFprobe(ctx context.Context, path string) VideoMeta {
	ffprobePath, err := exec.LookPath("ffprobe")
	if err != nil {
		return VideoMeta{}
	}
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(pCtx, ffprobePath,
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height,duration:stream_tags=rotate:stream_side_data=rotation:format=duration",
		"-of", "json",
		path,
	)
	raw, err := cmd.Output()
	if err != nil {
		return VideoMeta{}
	}
	var parsed struct {
		Streams []struct {
			Width        uint32            `json:"width"`
			Height       uint32            `json:"height"`
			Duration     string            `json:"duration"`
			Tags         map[string]string `json:"tags"`
			SideDataList []struct {
				Rotation int `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Streams) == 0 {
		return VideoMeta{}
	}
	st := parsed.Streams[0]
	w, h := st.Width, st.Height
	rot := 0
	if rStr := st.Tags["rotate"]; rStr != "" {
		rot, _ = strconv.Atoi(rStr)
	}
	for _, sd := range st.SideDataList {
		if sd.Rotation != 0 {
			rot = sd.Rotation
		}
	}
	rot = ((rot % 360) + 360) % 360
	if rot == 90 || rot == 270 {
		w, h = h, w
	}
	var dur uint32
	durStr := st.Duration
	if durStr == "" {
		durStr = parsed.Format.Duration
	}
	if f, err := strconv.ParseFloat(durStr, 64); err == nil && f > 0 {
		dur = uint32(math.Round(f))
		if dur == 0 {
			dur = 1
		}
	}
	return VideoMeta{Width: w, Height: h, Duration: dur}
}
