package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
)

const wfsStride = 16
const wfsMaximum = 256 * 1024

// WFS1 matches the firmware's esp-bench/aac_index.py format. Its offsets refer
// to the immutable recording source and its timestamps start at sample zero.
func buildWroverIndex(ctx context.Context, source string) ([]byte, error) {
	cmd := mediaCommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "a:0",
		"-show_packets", "-show_streams", "-show_entries",
		"stream=codec_name,profile,channels,sample_rate,time_base:packet=pts,duration,pos,size",
		"-of", "json", source)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	const maxProbeBytes = 16 << 20
	raw, err := io.ReadAll(io.LimitReader(pipe, maxProbeBytes))
	if len(raw) == maxProbeBytes || err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("oversized or incomplete AAC index probe")
	}
	if err = cmd.Wait(); err != nil {
		return nil, err
	}
	info, err := os.Stat(source)
	if err != nil {
		return nil, err
	}
	return parseWroverProbe(raw, info.Size())
}

func parseWroverProbe(raw []byte, size int64) ([]byte, error) {
	var doc struct {
		Streams []struct {
			Codec    string `json:"codec_name"`
			Profile  string
			Channels int
			Rate     string `json:"sample_rate"`
			TimeBase string `json:"time_base"`
		}
		Packets []struct {
			PTS      *int64
			Duration int64
			Position string `json:"pos"`
			Size     string
		}
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Streams) != 1 {
		return nil, errors.New("invalid AAC stream probe")
	}
	s := doc.Streams[0]
	n := len(doc.Packets)
	if s.Codec != "aac" || s.Profile != "LC" || s.Channels != 2 || s.Rate != "44100" || s.TimeBase != "1/44100" ||
		n == 0 || 24+8*((n+wfsStride-1)/wfsStride)+4*n > wfsMaximum || size <= 0 || size > math.MaxUint32 {
		return nil, errors.New("unsupported AAC seek layout")
	}
	checkpoints := make([]uint32, 0, 2*((n+wfsStride-1)/wfsStride))
	lengths, durations := make([]uint16, n), make([]uint16, n)
	var end, pts int64
	for i, packet := range doc.Packets {
		offset, posErr := strconv.ParseInt(packet.Position, 10, 64)
		length, sizeErr := strconv.ParseInt(packet.Size, 10, 64)
		if posErr != nil || sizeErr != nil || packet.PTS == nil || *packet.PTS != pts ||
			offset < 0 || offset > size || length <= 0 || length > math.MaxUint16 || length > size-offset ||
			(i != 0 && offset != end) || packet.Duration <= 0 || packet.Duration > math.MaxUint16 {
			return nil, errors.New("unsupported AAC packet")
		}
		if i%wfsStride == 0 {
			checkpoints = append(checkpoints, uint32(pts), uint32(offset))
		}
		lengths[i], durations[i] = uint16(length), uint16(packet.Duration)
		end, pts = offset+length, pts+packet.Duration
		if pts > math.MaxUint32 {
			return nil, errors.New("AAC sample timeline exceeds index")
		}
	}
	buffer := bytes.NewBufferString("WFS1")
	for _, values := range []any{[]uint32{uint32(size), 44100, uint32(pts), uint32(n), wfsStride}, checkpoints, lengths, durations} {
		if err := binary.Write(buffer, binary.LittleEndian, values); err != nil {
			return nil, err
		}
	}
	return buffer.Bytes(), nil
}

func prepareWroverIndexes(ctx context.Context, root, dir string, manifest recordingManifest) (map[string]podSyncAsset, error) {
	indexes := map[string]podSyncAsset{}
	seen := map[string]bool{}
	for _, track := range manifest.Tracks {
		for _, segment := range track.Segments {
			if seen[segment.Hash] || !validRevision(segment.Hash) {
				continue
			}
			seen[segment.Hash] = true
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			// Mini can play a wider range of captures. Leave unsupported
			// AAC layouts to the existing WROVER validation and fallback.
			if segment.Codec == "mp3" {
				continue
			}
			index, err := buildWroverIndex(ctx, filepath.Join(root, segment.filename()))
			if err != nil {
				continue
			}
			name := segment.Hash + ".wfs"
			if err := writeDurable(filepath.Join(dir, name), index); err != nil {
				return nil, err
			}
			indexes[segment.Hash] = podSyncAsset{name, "seek-index", int64(len(index)), digest(string(index))}
		}
	}
	return indexes, nil
}
