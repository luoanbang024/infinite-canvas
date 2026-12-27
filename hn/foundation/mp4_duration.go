package foundation

import (
	"encoding/binary"
	"io"
	"math"
	"os"
)

const (
	mp4MaxBoxes = 4096
)

// ProbeMP4DurationSeconds inspects ISO-BMFF boxes (moov -> mvhd) using stdlib only.
// Missing moov/mvhd, zero/indeterminate timescale or duration, and malformed/truncated
// box structures return (nil, nil) so archiving is never blocked by synthetic or odd MP4s.
func ProbeMP4DurationSeconds(path string) (*float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 8 {
		return nil, nil
	}
	return probeMP4DurationReaderAt(f, info.Size()), nil
}

func probeMP4DurationReaderAt(r io.ReaderAt, fileSize int64) *float64 {
	if fileSize < 8 {
		return nil
	}
	var offset int64
	for i := 0; i < mp4MaxBoxes && offset >= 0 && fileSize-offset >= 8; i++ {
		boxType, payloadStart, boxEnd, ok := readISOBoxHeader(r, offset, fileSize)
		if !ok {
			return nil
		}
		if boxType == "moov" {
			return scanMoovForDuration(r, payloadStart, boxEnd)
		}
		if boxEnd <= offset {
			return nil
		}
		offset = boxEnd
	}
	return nil
}

func scanMoovForDuration(r io.ReaderAt, start, end int64) *float64 {
	offset := start
	for i := 0; i < mp4MaxBoxes && offset >= 0 && end-offset >= 8; i++ {
		boxType, payloadStart, boxEnd, ok := readISOBoxHeader(r, offset, end)
		if !ok {
			return nil
		}
		if boxType == "mvhd" {
			return parseMvhdDuration(r, payloadStart, boxEnd)
		}
		if boxEnd <= offset {
			return nil
		}
		offset = boxEnd
	}
	return nil
}

func readISOBoxHeader(r io.ReaderAt, offset, containerEnd int64) (boxType string, payloadStart, boxEnd int64, ok bool) {
	if offset < 0 || offset > containerEnd || containerEnd-offset < 8 {
		return "", 0, 0, false
	}
	var hdr [16]byte
	if _, err := r.ReadAt(hdr[:8], offset); err != nil {
		return "", 0, 0, false
	}
	size32 := binary.BigEndian.Uint32(hdr[0:4])
	boxType = string(hdr[4:8])

	var headerSize int64 = 8
	var boxSize uint64
	remaining := uint64(containerEnd - offset)

	switch size32 {
	case 0:
		boxSize = remaining
	case 1:
		if containerEnd-offset < 16 {
			return "", 0, 0, false
		}
		if _, err := r.ReadAt(hdr[8:16], offset+8); err != nil {
			return "", 0, 0, false
		}
		headerSize = 16
		boxSize = binary.BigEndian.Uint64(hdr[8:16])
		if boxSize < uint64(headerSize) {
			return "", 0, 0, false
		}
	default:
		if size32 < 8 {
			return "", 0, 0, false
		}
		boxSize = uint64(size32)
	}

	if boxSize < uint64(headerSize) || boxSize > remaining {
		return "", 0, 0, false
	}
	payloadStart = offset + headerSize
	boxEnd = offset + int64(boxSize)
	if boxEnd <= offset || payloadStart > boxEnd || boxEnd > containerEnd {
		return "", 0, 0, false
	}
	return boxType, payloadStart, boxEnd, true
}

func parseMvhdDuration(r io.ReaderAt, start, end int64) *float64 {
	payloadLen := end - start
	if payloadLen < 20 {
		return nil
	}
	readLen := payloadLen
	if readLen > 32 {
		readLen = 32
	}
	buf := make([]byte, readLen)
	if _, err := r.ReadAt(buf, start); err != nil {
		return nil
	}

	version := buf[0]
	var timescale uint32
	var duration uint64

	switch version {
	case 0:
		timescale = binary.BigEndian.Uint32(buf[12:16])
		dur32 := binary.BigEndian.Uint32(buf[16:20])
		if timescale == 0 || dur32 == 0 || dur32 == math.MaxUint32 {
			return nil
		}
		duration = uint64(dur32)
	case 1:
		if len(buf) < 32 {
			return nil
		}
		timescale = binary.BigEndian.Uint32(buf[20:24])
		duration = binary.BigEndian.Uint64(buf[24:32])
		if timescale == 0 || duration == 0 || duration == math.MaxUint64 {
			return nil
		}
	default:
		return nil
	}

	sec := float64(duration) / float64(timescale)
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 {
		return nil
	}
	sec = math.Round(sec*1000) / 1000
	if sec <= 0 {
		return nil
	}
	return &sec
}
