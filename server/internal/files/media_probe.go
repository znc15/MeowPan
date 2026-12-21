package files

import (
	"context"
	"encoding/binary"
	"strings"
)

func (m *mediaMetadata) duration(samples uint64, rate uint32) {
	if rate == 0 {
		return
	}
	d := float64(samples) / float64(rate)
	m.Duration = &d
}

func (o *appObject) probeMedia(ctx context.Context) (mediaMetadata, error) {
	var m mediaMetadata
	b, err := o.read(ctx, 0, min(256<<10, o.size))
	if err != nil {
		return m, err
	}
	if len(b) < 12 {
		return m, errInvalid("媒体头不完整")
	}
	be, le := binary.BigEndian, binary.LittleEndian
	switch {
	case string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE":
		m.Format = "wav"
		var rate uint32
		for p := 12; p+8 <= len(b); {
			size := int(le.Uint32(b[p+4:]))
			switch string(b[p : p+4]) {
			case "fmt ":
				if size < 16 || p+8+size > len(b) {
					return m, errInvalid("WAV 格式无效")
				}
				if le.Uint16(b[p+8:]) == 1 {
					m.Codec = "PCM"
				}
				m.Channels = int(le.Uint16(b[p+10:]))
				m.SampleRate = int(le.Uint32(b[p+12:]))
				rate = le.Uint32(b[p+16:])
			case "data":
				m.duration(uint64(size), rate)
				return m, nil
			}
			p += 8 + size + size%2
		}
	case string(b[:4]) == "fLaC" && len(b) >= 42 && b[4]&127 == 0:
		m.Format = "flac"
		stream := be.Uint64(b[18:])
		m.SampleRate = int(stream >> 44)
		m.Channels = int(stream>>41&7) + 1
		if count := stream & 0xfffffffff; count != 0 {
			m.duration(count, uint32(m.SampleRate))
		}
		return m, nil
	case string(b[:4]) == "OggS" && len(b) >= 36:
		numSegs := int(b[26])
		dataOff := 27 + numSegs
		if dataOff+16 <= len(b) {
			hdr := b[dataOff:]
			switch {
			case string(hdr[:8]) == "OpusHead" && len(hdr) >= 16:
				m.Format = "opus"
				m.Codec = "Opus"
				m.Channels = int(hdr[9])
				m.SampleRate = 48000
				return m, nil
			case hdr[0] == 0x01 && string(hdr[1:7]) == "vorbis" && len(hdr) >= 16:
				m.Format = "ogg"
				m.Codec = "Vorbis"
				m.Channels = int(hdr[11])
				m.SampleRate = int(le.Uint32(hdr[12:16]))
				return m, nil
			}
		}
	case string(b[4:8]) == "ftyp":
		m.Format = "mp4"
		// A non-fast-start file may keep moov after gigabytes of sample data.
		for pos, i := int64(0), 0; pos+8 <= o.size && i < 64; i++ {
			head := b
			if pos+16 <= int64(len(b)) {
				head = b[pos:]
			} else {
				head, err = o.read(ctx, pos, min(16, o.size-pos))
				if err != nil {
					return m, err
				}
			}
			size, skip := mp4Size(head)
			if size < skip || size > o.size-pos {
				break
			}
			if string(head[4:8]) == "moov" {
				data, err := o.read(ctx, pos+skip, min(size-skip, 4<<20))
				if err != nil {
					return m, err
				}
				m.movie(data, 0)
				return m, nil
			}
			pos += size
		}
	case string(b[:3]) == "ID3" || b[0] == 255 && b[1]&224 == 224:
		pos := 0
		if string(b[:3]) == "ID3" {
			pos = 10 + int(b[6])<<21 + int(b[7])<<14 + int(b[8])<<7 + int(b[9])
			if pos+4 > len(b) && int64(pos) < o.size {
				b, err = o.read(ctx, int64(pos), min(4096, o.size-int64(pos)))
				if err != nil {
					return m, err
				}
				pos = 0
			}
		}
		for ; pos+4 <= len(b); pos++ {
			h := b[pos:]
			if h[0] != 255 || h[1]&230 != 226 || h[2]&12 == 12 {
				continue
			}
			version := h[1] >> 3 & 3
			if version == 1 {
				continue
			}
			m.Format = "mp3"
			m.Channels = 2
			if h[3]>>6 == 3 {
				m.Channels = 1
			}
			m.SampleRate = [3]int{44100, 48000, 32000}[h[2]>>2&3]
			samples := 1152
			if version != 3 {
				m.SampleRate /= 2
				samples = 576
			}
			if version == 0 {
				m.SampleRate /= 2
			}
			// VBR headers provide the actual frame count, unlike a first-frame bitrate estimate.
			for _, offset := range []int{13, 21, 36} {
				if len(h) >= offset+12 && (string(h[offset:offset+4]) == "Xing" || string(h[offset:offset+4]) == "Info") && h[offset+7]&1 != 0 {
					m.duration(uint64(be.Uint32(h[offset+8:]))*uint64(samples), uint32(m.SampleRate))
					break
				}
			}
			return m, nil
		}
	}
	return m, errInvalid("无法读取媒体信息")
}

func mp4Size(b []byte) (int64, int64) {
	n := binary.BigEndian.Uint32(b)
	if n == 1 && len(b) >= 16 {
		return int64(binary.BigEndian.Uint64(b[8:])), 16
	}
	return int64(n), 8
}

func (m *mediaMetadata) movie(b []byte, depth int) {
	if depth > 5 {
		return
	}
	be := binary.BigEndian
	for len(b) >= 8 {
		n, skip := mp4Size(b)
		if n < skip || n > int64(len(b)) {
			return
		}
		data := b[skip:n]
		switch string(b[4:8]) {
		case "trak", "mdia", "minf", "stbl":
			m.movie(data, depth+1)
		case "mvhd":
			if len(data) >= 32 && data[0] == 1 {
				m.duration(be.Uint64(data[24:]), be.Uint32(data[20:]))
			} else if len(data) >= 20 && data[0] == 0 {
				m.duration(uint64(be.Uint32(data[16:])), be.Uint32(data[12:]))
			}
		case "tkhd":
			if len(data) >= 84 {
				w, h := int(be.Uint16(data[len(data)-8:])), int(be.Uint16(data[len(data)-4:]))
				if w > 0 && h > 0 {
					m.Width, m.Height = w, h
				}
			}
		case "stsd":
			if len(data) >= 16 {
				codec := strings.TrimSpace(string(data[12:16]))
				if codec != "" {
					if m.Codec != "" {
						m.Codec += " / "
					}
					m.Codec += codec
				}
			}
		}
		b = b[n:]
	}
}
