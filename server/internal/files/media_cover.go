package files

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"path"
	"strings"
	"unicode/utf16"
)

const (
	maxAudioCoverHeaderBytes = 8 << 20
	maxAudioCoverImageBytes  = 8 << 20
	maxAudioRangeBudgetBytes = 12 << 20
)

// AudioTags holds basic embedded audio metadata extracted alongside cover art.
type AudioTags struct {
	Title  string
	Artist string
	Album  string
}

type objectReadSeeker struct {
	ctx       context.Context
	obj       *appObject
	pos       int64
	buf       []byte
	bufStart  int64
	totalRead int64
}

func newObjectReadSeeker(ctx context.Context, o *appObject) *objectReadSeeker {
	return &objectReadSeeker{ctx: ctx, obj: o}
}

func (r *objectReadSeeker) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.pos >= r.obj.size {
		return 0, io.EOF
	}
	// Serve from buffered window if available.
	if r.pos >= r.bufStart && r.pos < r.bufStart+int64(len(r.buf)) {
		off := int(r.pos - r.bufStart)
		n := copy(p, r.buf[off:])
		r.pos += int64(n)
		return n, nil
	}
	remaining := r.obj.size - r.pos
	want := int64(len(p))
	const minFetch = 64 << 10
	fetch := want
	if fetch < minFetch {
		fetch = minFetch
	}
	if fetch > remaining {
		fetch = remaining
	}
	if r.totalRead+fetch > maxAudioRangeBudgetBytes {
		if want <= remaining && r.totalRead+want <= maxAudioRangeBudgetBytes {
			fetch = want
		} else {
			return 0, io.EOF
		}
	}
	data, err := r.obj.read(r.ctx, r.pos, fetch)
	if err != nil {
		return 0, err
	}
	r.totalRead += int64(len(data))
	if int64(len(data)) <= minFetch {
		r.buf = data
		r.bufStart = r.pos
	} else {
		r.buf = nil
		r.bufStart = 0
	}
	n := copy(p, data)
	r.pos += int64(n)
	return n, nil
}

func (r *objectReadSeeker) Seek(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = r.pos + offset
	case io.SeekEnd:
		target = r.obj.size + offset
	default:
		return 0, errors.New("invalid seek whence")
	}
	if target < 0 {
		return 0, errors.New("negative seek position")
	}
	if target > r.obj.size {
		target = r.obj.size
	}
	r.pos = target
	return r.pos, nil
}

func isWebP(b []byte) bool {
	return len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP"
}

func looksLikeCoverImage(b []byte) bool {
	if len(b) < 12 || len(b) > maxAudioCoverImageBytes {
		return false
	}
	switch {
	case b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF: // JPEG
		return true
	case bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}): // PNG
		return true
	case bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a")): // GIF
		return true
	case isWebP(b): // WebP
		return true
	default:
		return false
	}
}

// extractAudioCover extracts embedded cover art and basic tags from MP3 (ID3v2),
// FLAC, M4A/MP4/AAC, and OGG/Opus audio streams without downloading full files.
func extractAudioCover(r io.ReadSeeker, size int64, name, mime string) ([]byte, AudioTags) {
	var tags AudioTags
	if r == nil || size < 12 {
		return nil, tags
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, tags
	}
	var head [16]byte
	n, err := io.ReadFull(r, head[:min(int64(len(head)), size)])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, tags
	}
	if n < 8 {
		return nil, tags
	}
	switch {
	case string(head[:3]) == "ID3":
		return extractID3Cover(r, size)
	case string(head[:4]) == "fLaC":
		return extractFLACCover(r, size)
	case string(head[4:8]) == "ftyp":
		return extractMP4Cover(r, size)
	case string(head[:4]) == "OggS":
		return extractOGGCover(r, size)
	}
	ext := strings.ToLower(path.Ext(name))
	mt := strings.ToLower(mime)
	if ext == ".mp4" || ext == ".m4a" || ext == ".aac" || strings.Contains(mt, "mp4") || strings.Contains(mt, "aac") {
		return extractMP4Cover(r, size)
	}
	return nil, tags
}

// ---------- MP3 / ID3v2 (v2.2, v2.3, v2.4) ----------

func decodeSynchsafe32(b []byte) uint32 {
	return uint32(b[0]&0x7F)<<21 | uint32(b[1]&0x7F)<<14 | uint32(b[2]&0x7F)<<7 | uint32(b[3]&0x7F)
}

func undoUnsync(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		out = append(out, b[i])
		if b[i] == 0xFF && i+1 < len(b) && b[i+1] == 0x00 {
			i++
		}
	}
	return out
}

func decodeID3Text(encoding byte, raw []byte) string {
	switch encoding {
	case 0: // ISO-8859-1
		raw = bytes.TrimRight(raw, "\x00")
		runes := make([]rune, len(raw))
		for i, c := range raw {
			runes[i] = rune(c)
		}
		return strings.TrimSpace(string(runes))
	case 1, 2: // UTF-16 with BOM (1) or UTF-16BE (2)
		if len(raw) < 2 {
			return ""
		}
		var order binary.ByteOrder = binary.BigEndian
		data := raw
		if encoding == 1 && len(data) >= 2 {
			if data[0] == 0xFF && data[1] == 0xFE {
				order = binary.LittleEndian
				data = data[2:]
			} else if data[0] == 0xFE && data[1] == 0xFF {
				order = binary.BigEndian
				data = data[2:]
			}
		}
		u16 := make([]uint16, 0, len(data)/2)
		for i := 0; i+1 < len(data); i += 2 {
			v := order.Uint16(data[i:])
			if v == 0 {
				break
			}
			u16 = append(u16, v)
		}
		return strings.TrimSpace(string(utf16.Decode(u16)))
	case 3: // UTF-8
		return strings.TrimSpace(string(bytes.TrimRight(raw, "\x00")))
	default:
		return strings.TrimSpace(string(bytes.TrimRight(raw, "\x00")))
	}
}

func skipID3NullString(encoding byte, data []byte) ([]byte, bool) {
	if encoding == 1 || encoding == 2 {
		for i := 0; i+1 < len(data); i += 2 {
			if data[i] == 0 && data[i+1] == 0 {
				return data[i+2:], true
			}
		}
		return nil, false
	}
	idx := bytes.IndexByte(data, 0)
	if idx < 0 {
		return nil, false
	}
	return data[idx+1:], true
}

func parseID3APIC(frame []byte) (picType byte, img []byte, ok bool) {
	if len(frame) < 4 {
		return 0, nil, false
	}
	enc := frame[0]
	rest := frame[1:]
	mimeEnd := bytes.IndexByte(rest, 0)
	if mimeEnd < 0 || mimeEnd+2 > len(rest) {
		return 0, nil, false
	}
	mimeStr := string(rest[:mimeEnd])
	if mimeStr == "-->" {
		return 0, nil, false
	}
	picType = rest[mimeEnd+1]
	afterDesc, found := skipID3NullString(enc, rest[mimeEnd+2:])
	if !found || len(afterDesc) == 0 {
		return 0, nil, false
	}
	if !looksLikeCoverImage(afterDesc) {
		return 0, nil, false
	}
	return picType, afterDesc, true
}

func parseID3PIC(frame []byte) (picType byte, img []byte, ok bool) {
	// ID3v2.2 PIC: encoding(1) + format(3) + picType(1) + description(null-terminated) + data
	if len(frame) < 6 {
		return 0, nil, false
	}
	enc := frame[0]
	if string(frame[1:4]) == "-->" {
		return 0, nil, false
	}
	picType = frame[4]
	afterDesc, found := skipID3NullString(enc, frame[5:])
	if !found || len(afterDesc) == 0 || !looksLikeCoverImage(afterDesc) {
		return 0, nil, false
	}
	return picType, afterDesc, true
}

func extractID3Cover(r io.ReadSeeker, size int64) ([]byte, AudioTags) {
	var tags AudioTags
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, tags
	}
	var hdr [10]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, tags
	}
	if string(hdr[:3]) != "ID3" {
		return nil, tags
	}
	ver := hdr[3]
	if ver < 2 || ver > 4 {
		return nil, tags
	}
	flags := hdr[5]
	tagSize := int64(decodeSynchsafe32(hdr[6:10]))
	if tagSize <= 0 {
		return nil, tags
	}
	if tagSize > maxAudioCoverHeaderBytes {
		tagSize = maxAudioCoverHeaderBytes
	}
	if tagSize > size-10 {
		tagSize = size - 10
	}
	if tagSize <= 0 {
		return nil, tags
	}
	body := make([]byte, tagSize)
	n, err := io.ReadFull(r, body)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, tags
	}
	body = body[:n]

	globalUnsync := flags&0x80 != 0
	if ver <= 3 && globalUnsync {
		body = undoUnsync(body)
	}
	pos := 0
	if ver >= 3 && flags&0x40 != 0 && len(body) >= 4 {
		var extSize int
		if ver == 4 {
			extSize = int(decodeSynchsafe32(body[:4]))
		} else {
			extSize = 4 + int(binary.BigEndian.Uint32(body[:4]))
		}
		if extSize > 0 && extSize < len(body) {
			pos = extSize
		}
	}

	var bestCover []byte
	bestPriority := -1

	considerCover := func(picType byte, img []byte) {
		prio := 1
		if picType == 0x03 { // Cover (front)
			prio = 3
		} else if picType == 0x00 { // Other
			prio = 2
		}
		if prio > bestPriority {
			bestPriority = prio
			bestCover = append([]byte(nil), img...)
		}
	}

	if ver == 2 {
		for pos+6 <= len(body) {
			if body[pos] == 0 {
				break
			}
			id := string(body[pos : pos+3])
			fSize := int(body[pos+3])<<16 | int(body[pos+4])<<8 | int(body[pos+5])
			pos += 6
			if fSize <= 0 || pos+fSize > len(body) {
				break
			}
			frame := body[pos : pos+fSize]
			pos += fSize
			switch id {
			case "TT2":
				if len(frame) > 1 && tags.Title == "" {
					tags.Title = decodeID3Text(frame[0], frame[1:])
				}
			case "TP1":
				if len(frame) > 1 && tags.Artist == "" {
					tags.Artist = decodeID3Text(frame[0], frame[1:])
				}
			case "TAL":
				if len(frame) > 1 && tags.Album == "" {
					tags.Album = decodeID3Text(frame[0], frame[1:])
				}
			case "PIC":
				if pt, img, ok := parseID3PIC(frame); ok {
					considerCover(pt, img)
				}
			}
		}
		return bestCover, tags
	}

	// ID3v2.3 / ID3v2.4
	for pos+10 <= len(body) {
		if body[pos] == 0 {
			break
		}
		id := string(body[pos : pos+4])
		var fSize int
		if ver == 4 {
			if body[pos+4]&0x80 != 0 || body[pos+5]&0x80 != 0 || body[pos+6]&0x80 != 0 || body[pos+7]&0x80 != 0 {
				fSize = int(binary.BigEndian.Uint32(body[pos+4 : pos+8]))
			} else {
				fSize = int(decodeSynchsafe32(body[pos+4 : pos+8]))
			}
		} else {
			fSize = int(binary.BigEndian.Uint32(body[pos+4 : pos+8]))
		}
		fFlags1 := body[pos+9]
		pos += 10
		if fSize <= 0 || pos+fSize > len(body) {
			break
		}
		frame := body[pos : pos+fSize]
		pos += fSize

		if ver == 4 {
			if fFlags1&0x0C != 0 { // compressed or encrypted
				continue
			}
			if globalUnsync || fFlags1&0x02 != 0 {
				frame = undoUnsync(frame)
			}
			if fFlags1&0x40 != 0 && len(frame) >= 1 {
				frame = frame[1:]
			}
			if fFlags1&0x01 != 0 && len(frame) >= 4 {
				frame = frame[4:]
			}
		} else {
			if fFlags1&0xC0 != 0 { // compressed or encrypted
				continue
			}
			if fFlags1&0x20 != 0 && len(frame) >= 1 {
				frame = frame[1:]
			}
		}

		switch id {
		case "TIT2":
			if len(frame) > 1 && tags.Title == "" {
				tags.Title = decodeID3Text(frame[0], frame[1:])
			}
		case "TPE1":
			if len(frame) > 1 && tags.Artist == "" {
				tags.Artist = decodeID3Text(frame[0], frame[1:])
			}
		case "TALB":
			if len(frame) > 1 && tags.Album == "" {
				tags.Album = decodeID3Text(frame[0], frame[1:])
			}
		case "APIC":
			if pt, img, ok := parseID3APIC(frame); ok {
				considerCover(pt, img)
			}
		}
	}
	return bestCover, tags
}

// ---------- FLAC & VorbisComment ----------

func parseFLACPictureBlock(b []byte) (picType uint32, img []byte, ok bool) {
	if len(b) < 32 {
		return 0, nil, false
	}
	be := binary.BigEndian
	picType = be.Uint32(b[0:4])
	pos := 4
	mimeLen := int(be.Uint32(b[pos : pos+4]))
	pos += 4
	if mimeLen < 0 || pos+mimeLen+4 > len(b) {
		return 0, nil, false
	}
	mimeStr := string(b[pos : pos+mimeLen])
	if mimeStr == "-->" {
		return 0, nil, false
	}
	pos += mimeLen
	descLen := int(be.Uint32(b[pos : pos+4]))
	pos += 4
	if descLen < 0 || pos+descLen+20 > len(b) {
		return 0, nil, false
	}
	pos += descLen
	pos += 16 // width, height, depth, indexed colors
	dataLen := int(be.Uint32(b[pos : pos+4]))
	pos += 4
	if dataLen <= 0 || pos+dataLen > len(b) {
		return 0, nil, false
	}
	img = b[pos : pos+dataLen]
	if !looksLikeCoverImage(img) {
		return 0, nil, false
	}
	return picType, img, true
}

func parseVorbisComment(b []byte, tags *AudioTags) (cover []byte) {
	if len(b) < 8 {
		return nil
	}
	le := binary.LittleEndian
	vendorLen := int(le.Uint32(b[0:4]))
	pos := 4
	if vendorLen < 0 || pos+vendorLen+4 > len(b) {
		return nil
	}
	pos += vendorLen
	count := int(le.Uint32(b[pos : pos+4]))
	pos += 4
	if count < 0 || count > 4096 {
		count = 4096
	}
	bestPriority := -1
	for i := 0; i < count && pos+4 <= len(b); i++ {
		cLen := int(le.Uint32(b[pos : pos+4]))
		pos += 4
		if cLen < 0 || pos+cLen > len(b) {
			break
		}
		entry := b[pos : pos+cLen]
		pos += cLen
		eq := bytes.IndexByte(entry, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToUpper(string(entry[:eq]))
		val := entry[eq+1:]
		switch key {
		case "TITLE":
			if tags.Title == "" {
				tags.Title = strings.TrimSpace(string(val))
			}
		case "ARTIST":
			if tags.Artist == "" {
				tags.Artist = strings.TrimSpace(string(val))
			}
		case "ALBUM":
			if tags.Album == "" {
				tags.Album = strings.TrimSpace(string(val))
			}
		case "METADATA_BLOCK_PICTURE":
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(val)))
			if err != nil {
				raw, err = base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(val)))
			}
			if err != nil {
				continue
			}
			if pt, img, ok := parseFLACPictureBlock(raw); ok {
				prio := 1
				if pt == 3 {
					prio = 3
				} else if pt == 0 {
					prio = 2
				}
				if prio > bestPriority {
					bestPriority = prio
					cover = append([]byte(nil), img...)
				}
			}
		}
	}
	return cover
}

func extractFLACCover(r io.ReadSeeker, size int64) ([]byte, AudioTags) {
	var tags AudioTags
	if _, err := r.Seek(4, io.SeekStart); err != nil {
		return nil, tags
	}
	var bestCover []byte
	bestPriority := -1
	var bytesRead int64 = 4

	for i := 0; i < 128 && bytesRead < maxAudioCoverHeaderBytes && bytesRead < size; i++ {
		var hdr [4]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			break
		}
		bytesRead += 4
		isLast := hdr[0]&0x80 != 0
		blockType := hdr[0] & 0x7F
		blockLen := int64(hdr[1])<<16 | int64(hdr[2])<<8 | int64(hdr[3])
		if blockLen < 0 || bytesRead+blockLen > size {
			break
		}
		switch blockType {
		case 4, 6: // VORBIS_COMMENT or PICTURE
			if blockLen > maxAudioCoverHeaderBytes || bytesRead+blockLen > maxAudioCoverHeaderBytes {
				if _, err := r.Seek(blockLen, io.SeekCurrent); err != nil {
					return bestCover, tags
				}
			} else {
				buf := make([]byte, blockLen)
				if _, err := io.ReadFull(r, buf); err != nil {
					return bestCover, tags
				}
				if blockType == 4 {
					if vcCover := parseVorbisComment(buf, &tags); len(vcCover) > 0 && bestPriority < 1 {
						bestPriority = 1
						bestCover = vcCover
					}
				} else if pt, img, ok := parseFLACPictureBlock(buf); ok {
					prio := 1
					if pt == 3 {
						prio = 3
					} else if pt == 0 {
						prio = 2
					}
					if prio > bestPriority {
						bestPriority = prio
						bestCover = append([]byte(nil), img...)
					}
				}
			}
		default:
			if _, err := r.Seek(blockLen, io.SeekCurrent); err != nil {
				return bestCover, tags
			}
		}
		bytesRead += blockLen
		if isLast {
			break
		}
	}
	return bestCover, tags
}

// ---------- M4A / MP4 / AAC ----------

func extractMP4Cover(r io.ReadSeeker, size int64) ([]byte, AudioTags) {
	var tags AudioTags
	pos := int64(0)
	for i := 0; i < 128 && pos+8 <= size; i++ {
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			break
		}
		var hdr [16]byte
		toRead := min(int64(16), size-pos)
		if _, err := io.ReadFull(r, hdr[:toRead]); err != nil {
			break
		}
		boxSize, skip := mp4Size(hdr[:toRead])
		if boxSize == 0 {
			boxSize = size - pos
		}
		if boxSize < skip || boxSize > size-pos {
			break
		}
		kind := string(hdr[4:8])
		if kind == "moov" {
			payloadLen := min(boxSize-skip, maxAudioCoverHeaderBytes)
			if _, err := r.Seek(pos+skip, io.SeekStart); err != nil {
				break
			}
			data := make([]byte, payloadLen)
			n, err := io.ReadFull(r, data)
			if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			var cover []byte
			walkMP4Meta(data[:n], 0, &cover, &tags)
			return cover, tags
		}
		pos += boxSize
	}
	return nil, tags
}

func walkMP4Meta(b []byte, depth int, cover *[]byte, tags *AudioTags) {
	if depth > 6 {
		return
	}
	for len(b) >= 8 {
		boxSize, skip := mp4Size(b)
		if boxSize == 0 {
			boxSize = int64(len(b))
		}
		if boxSize < skip || boxSize > int64(len(b)) {
			return
		}
		kind := string(b[4:8])
		payload := b[skip:boxSize]
		switch kind {
		case "udta":
			walkMP4Meta(payload, depth+1, cover, tags)
		case "meta":
			// ISO BMFF meta is a FullBox with 4-byte version+flags header before child atoms.
			if len(payload) > 4 {
				walkMP4Meta(payload[4:], depth+1, cover, tags)
			}
			// Some non-standard encoders omit the 4-byte FullBox header.
			if len(*cover) == 0 && tags.Title == "" && tags.Artist == "" && tags.Album == "" {
				walkMP4Meta(payload, depth+1, cover, tags)
			}
		case "ilst":
			parseMP4Ilst(payload, cover, tags)
		}
		b = b[boxSize:]
	}
}

func parseMP4Ilst(b []byte, cover *[]byte, tags *AudioTags) {
	for len(b) >= 8 {
		boxSize, skip := mp4Size(b)
		if boxSize == 0 {
			boxSize = int64(len(b))
		}
		if boxSize < skip || boxSize > int64(len(b)) {
			return
		}
		kind := string(b[4:8])
		payload := b[skip:boxSize]
		switch kind {
		case "covr":
			if len(*cover) == 0 {
				if data := extractMP4DataAtom(payload); looksLikeCoverImage(data) {
					*cover = append([]byte(nil), data...)
				}
			}
		case "\xa9nam":
			if tags.Title == "" {
				if data := extractMP4DataAtom(payload); len(data) > 0 {
					tags.Title = strings.TrimSpace(string(data))
				}
			}
		case "\xa9ART":
			if tags.Artist == "" {
				if data := extractMP4DataAtom(payload); len(data) > 0 {
					tags.Artist = strings.TrimSpace(string(data))
				}
			}
		case "\xa9alb":
			if tags.Album == "" {
				if data := extractMP4DataAtom(payload); len(data) > 0 {
					tags.Album = strings.TrimSpace(string(data))
				}
			}
		}
		b = b[boxSize:]
	}
}

func extractMP4DataAtom(b []byte) []byte {
	for len(b) >= 8 {
		boxSize, skip := mp4Size(b)
		if boxSize == 0 {
			boxSize = int64(len(b))
		}
		if boxSize < skip || boxSize > int64(len(b)) {
			return nil
		}
		if string(b[4:8]) == "data" && boxSize-skip > 8 {
			// data atom payload starts with 4-byte type indicator + 4-byte locale.
			return b[skip+8 : boxSize]
		}
		b = b[boxSize:]
	}
	return nil
}

// ---------- OGG / Opus ----------

func extractOGGCover(r io.ReadSeeker, size int64) ([]byte, AudioTags) {
	var tags AudioTags
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, tags
	}
	var packet bytes.Buffer
	var bytesRead int64
	packetsSeen := 0

	for pages := 0; pages < 256 && bytesRead < maxAudioCoverHeaderBytes && bytesRead < size && packetsSeen < 6; pages++ {
		var hdr [27]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			break
		}
		bytesRead += 27
		if string(hdr[:4]) != "OggS" {
			break
		}
		continued := hdr[5]&0x01 != 0
		numSegs := int(hdr[26])
		if numSegs == 0 {
			continue
		}
		lacing := make([]byte, numSegs)
		if _, err := io.ReadFull(r, lacing); err != nil {
			break
		}
		bytesRead += int64(numSegs)
		var pageDataLen int64
		for _, seg := range lacing {
			pageDataLen += int64(seg)
		}
		if bytesRead+pageDataLen > maxAudioCoverHeaderBytes || bytesRead+pageDataLen > size {
			break
		}
		pageData := make([]byte, pageDataLen)
		if _, err := io.ReadFull(r, pageData); err != nil {
			break
		}
		bytesRead += pageDataLen

		if !continued && packet.Len() > 0 {
			packet.Reset()
		}
		off := 0
		for _, seg := range lacing {
			segLen := int(seg)
			if off+segLen > len(pageData) {
				break
			}
			packet.Write(pageData[off : off+segLen])
			off += segLen
			if segLen < 255 {
				pkt := packet.Bytes()
				packetsSeen++
				var vc []byte
				switch {
				case len(pkt) > 8 && string(pkt[:8]) == "OpusTags":
					vc = pkt[8:]
				case len(pkt) > 7 && pkt[0] == 0x03 && string(pkt[1:7]) == "vorbis":
					vc = pkt[7:]
				}
				if vc != nil {
					cover := parseVorbisComment(vc, &tags)
					return cover, tags
				}
				packet.Reset()
			}
		}
	}
	return nil, tags
}
