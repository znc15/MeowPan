package files_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func syntheticCoverPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func syntheticCoverJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 220, G: 80, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func encodeSynchsafe(n int) [4]byte {
	return [4]byte{
		byte((n >> 21) & 0x7F),
		byte((n >> 14) & 0x7F),
		byte((n >> 7) & 0x7F),
		byte(n & 0x7F),
	}
}

func buildSyntheticMP3WithID3v23(title, artist, album, imgMime string, cover []byte) []byte {
	makeFrame := func(id string, payload []byte) []byte {
		var f bytes.Buffer
		f.WriteString(id)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(payload)))
		f.Write(sz[:])
		f.Write([]byte{0, 0})
		f.Write(payload)
		return f.Bytes()
	}
	textPayload := func(s string) []byte {
		return append([]byte{3}, []byte(s)...) // UTF-8
	}
	var frames bytes.Buffer
	frames.Write(makeFrame("TIT2", textPayload(title)))
	frames.Write(makeFrame("TPE1", textPayload(artist)))
	frames.Write(makeFrame("TALB", textPayload(album)))
	if len(cover) > 0 {
		var apic bytes.Buffer
		apic.WriteByte(0) // ISO-8859-1
		apic.WriteString(imgMime)
		apic.WriteByte(0)
		apic.WriteByte(0x03) // Front Cover
		apic.WriteString("cover")
		apic.WriteByte(0)
		apic.Write(cover)
		frames.Write(makeFrame("APIC", apic.Bytes()))
	}

	var out bytes.Buffer
	out.WriteString("ID3")
	out.Write([]byte{3, 0, 0}) // v2.3.0, flags=0
	sz := encodeSynchsafe(frames.Len())
	out.Write(sz[:])
	out.Write(frames.Bytes())
	// Minimal valid MPEG1 Layer3 44.1kHz stereo frame header.
	out.Write([]byte{0xFF, 0xFB, 0x90, 0x00})
	out.Write(make([]byte, 413))
	return out.Bytes()
}

func buildFLACPictureBlock(imgMime string, cover []byte) []byte {
	var pic bytes.Buffer
	var u32 [4]byte
	put := func(v uint32) {
		binary.BigEndian.PutUint32(u32[:], v)
		pic.Write(u32[:])
	}
	put(3) // Front Cover
	put(uint32(len(imgMime)))
	pic.WriteString(imgMime)
	put(0) // description len
	put(0)
	put(0)
	put(0)
	put(0)
	put(uint32(len(cover)))
	pic.Write(cover)
	return pic.Bytes()
}

func buildVorbisCommentPayload(comments []string) []byte {
	var vc bytes.Buffer
	var u32 [4]byte
	putLE := func(v uint32) {
		binary.LittleEndian.PutUint32(u32[:], v)
		vc.Write(u32[:])
	}
	vendor := "meowpan-test"
	putLE(uint32(len(vendor)))
	vc.WriteString(vendor)
	putLE(uint32(len(comments)))
	for _, c := range comments {
		putLE(uint32(len(c)))
		vc.WriteString(c)
	}
	return vc.Bytes()
}

func buildSyntheticFLAC(title, artist, album, imgMime string, cover []byte) []byte {
	writeBlock := func(out *bytes.Buffer, last bool, blockType byte, payload []byte) {
		hdr := blockType & 0x7F
		if last {
			hdr |= 0x80
		}
		out.WriteByte(hdr)
		n := len(payload)
		out.Write([]byte{byte(n >> 16), byte(n >> 8), byte(n)})
		out.Write(payload)
	}
	var out bytes.Buffer
	out.WriteString("fLaC")
	// STREAMINFO (34 bytes): 44100 Hz, 2 channels, 44100 samples (1s)
	streamInfo := make([]byte, 34)
	val := (uint64(44100) << 44) | (uint64(1) << 41) | uint64(44100)
	binary.BigEndian.PutUint64(streamInfo[10:18], val)
	vc := buildVorbisCommentPayload([]string{
		"TITLE=" + title,
		"ARTIST=" + artist,
		"ALBUM=" + album,
	})
	writeBlock(&out, false, 0, streamInfo)
	if len(cover) > 0 {
		writeBlock(&out, false, 4, vc)
		writeBlock(&out, true, 6, buildFLACPictureBlock(imgMime, cover))
	} else {
		writeBlock(&out, true, 4, vc)
	}
	out.Write(make([]byte, 64))
	return out.Bytes()
}

func buildSyntheticM4A(title, artist, album string, cover []byte) []byte {
	atom := func(kind string, payload []byte) []byte {
		hdr := make([]byte, 8)
		binary.BigEndian.PutUint32(hdr[0:4], uint32(8+len(payload)))
		copy(hdr[4:8], kind)
		return append(hdr, payload...)
	}
	dataAtom := func(dataType uint32, body []byte) []byte {
		payload := make([]byte, 8+len(body))
		binary.BigEndian.PutUint32(payload[0:4], dataType)
		copy(payload[8:], body)
		return atom("data", payload)
	}
	var ilst bytes.Buffer
	ilst.Write(atom("\xa9nam", dataAtom(1, []byte(title))))
	ilst.Write(atom("\xa9ART", dataAtom(1, []byte(artist))))
	ilst.Write(atom("\xa9alb", dataAtom(1, []byte(album))))
	if len(cover) > 0 {
		ilst.Write(atom("covr", dataAtom(13, cover)))
	}
	metaPayload := append([]byte{0, 0, 0, 0}, atom("ilst", ilst.Bytes())...)
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:16], 1000)
	binary.BigEndian.PutUint32(mvhd[16:20], 2500)
	moov := atom("moov", append(atom("mvhd", mvhd), atom("udta", atom("meta", metaPayload))...))

	var out bytes.Buffer
	out.Write(atom("ftyp", []byte("M4A \x00\x00\x00\x00M4A isom")))
	out.Write(atom("mdat", make([]byte, 32<<10))) // trailing moov after mdat
	out.Write(moov)
	return out.Bytes()
}

func buildSyntheticOpusOGG(title, artist, album, imgMime string, cover []byte) []byte {
	writePage := func(out *bytes.Buffer, seq uint32, pkt []byte) {
		var lacing []byte
		rem := len(pkt)
		for rem >= 255 {
			lacing = append(lacing, 255)
			rem -= 255
		}
		lacing = append(lacing, byte(rem))
		var hdr [27]byte
		copy(hdr[:4], "OggS")
		binary.LittleEndian.PutUint32(hdr[18:22], seq)
		hdr[26] = byte(len(lacing))
		out.Write(hdr[:])
		out.Write(lacing)
		out.Write(pkt)
	}
	var out bytes.Buffer
	opusHead := make([]byte, 19)
	copy(opusHead[:8], "OpusHead")
	opusHead[8] = 1
	opusHead[9] = 2
	writePage(&out, 0, opusHead)

	comments := []string{
		"TITLE=" + title,
		"ARTIST=" + artist,
		"ALBUM=" + album,
	}
	if len(cover) > 0 {
		picBlock := buildFLACPictureBlock(imgMime, cover)
		comments = append(comments, "METADATA_BLOCK_PICTURE="+base64.StdEncoding.EncodeToString(picBlock))
	}
	opusTags := append([]byte("OpusTags"), buildVorbisCommentPayload(comments)...)
	writePage(&out, 1, opusTags)
	return out.Bytes()
}

func TestAudioCoverExtractionAndThumbnails(t *testing.T) {
	f := appSite(t)
	pngCover := syntheticCoverPNG(t, 640, 480)
	jpgCover := syntheticCoverJPEG(t, 500, 500)

	cases := []struct {
		name      string
		filename  string
		payload   []byte
		wantTitle string
		wantArt   string
		wantAlb   string
		wantW     int
		wantH     int
	}{
		{
			name:      "MP3 ID3v2.3 PNG cover",
			filename:  "track.mp3",
			payload:   buildSyntheticMP3WithID3v23("Midnight Song", "Meow Artist", "First Album", "image/png", pngCover),
			wantTitle: "Midnight Song",
			wantArt:   "Meow Artist",
			wantAlb:   "First Album",
			wantW:     320,
			wantH:     240,
		},
		{
			name:      "FLAC PICTURE JPEG cover",
			filename:  "lossless.flac",
			payload:   buildSyntheticFLAC("Crystal Clear", "FLAC Band", "Studio Master", "image/jpeg", jpgCover),
			wantTitle: "Crystal Clear",
			wantArt:   "FLAC Band",
			wantAlb:   "Studio Master",
			wantW:     320,
			wantH:     320,
		},
		{
			name:      "M4A covr atom JPEG cover with trailing moov",
			filename:  "melody.m4a",
			payload:   buildSyntheticM4A("Apple Tune", "AAC Singer", "Late Night", jpgCover),
			wantTitle: "Apple Tune",
			wantArt:   "AAC Singer",
			wantAlb:   "Late Night",
			wantW:     320,
			wantH:     320,
		},
		{
			name:      "Opus OGG METADATA_BLOCK_PICTURE cover",
			filename:  "voice.ogg",
			payload:   buildSyntheticOpusOGG("Opus Track", "Open Artist", "Ogg Album", "image/png", pngCover),
			wantTitle: "Opus Track",
			wantArt:   "Open Artist",
			wantAlb:   "Ogg Album",
			wantW:     320,
			wantH:     240,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := f.put("root", tc.filename, tc.payload)

			thumbResp := f.call("alice", "GET", "files/"+id+"/thumbnail", "", 200)
			if ct := thumbResp.Header().Get("Content-Type"); ct != "image/jpeg" {
				t.Fatalf("thumbnail Content-Type = %q, want image/jpeg", ct)
			}
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(thumbResp.Body.Bytes()))
			if err != nil {
				t.Fatalf("decode thumbnail jpeg: %v", err)
			}
			if cfg.Width != tc.wantW || cfg.Height != tc.wantH {
				t.Fatalf("thumbnail dims = %dx%d, want %dx%d", cfg.Width, cfg.Height, tc.wantW, tc.wantH)
			}

			mediaResp := f.call("alice", "GET", "files/"+id+"/media", "", 200)
			var parsed struct {
				Data struct {
					Title    string `json:"title"`
					Artist   string `json:"artist"`
					Album    string `json:"album"`
					HasCover bool   `json:"has_cover"`
				} `json:"data"`
			}
			if err := json.Unmarshal(mediaResp.Body.Bytes(), &parsed); err != nil {
				t.Fatalf("unmarshal media: %v", err)
			}
			if parsed.Data.Title != tc.wantTitle || parsed.Data.Artist != tc.wantArt || parsed.Data.Album != tc.wantAlb || !parsed.Data.HasCover {
				t.Fatalf("unexpected media metadata: %+v", parsed.Data)
			}
		})
	}

	t.Run("Audio without embedded cover caches empty thumbnail and returns 404", func(t *testing.T) {
		noCoverMP3 := buildSyntheticMP3WithID3v23("No Cover Track", "Solo", "Plain", "", nil)
		id := f.put("root", "nocover.mp3", noCoverMP3)

		resp := f.call("alice", "GET", "files/"+id+"/thumbnail", "", 404)
		if !bytes.Contains(resp.Body.Bytes(), []byte("RESOURCE_NOT_FOUND")) {
			t.Fatalf("expected RESOURCE_NOT_FOUND, got %s", resp.Body.String())
		}

		// Verify metadata is cached in file_media with has_cover=false and second call also returns 404 from cache.
		var cachedCount int
		if err := f.d.QueryRow(t.Context(), `SELECT COUNT(*) FROM file_media fm JOIN nodes n ON n.object_id=fm.object_id WHERE n.id=?`, id).Scan(&cachedCount); err != nil || cachedCount != 1 {
			t.Fatalf("expected 1 cached file_media row, got %d (err=%v)", cachedCount, err)
		}
		f.call("alice", "GET", "files/"+id+"/thumbnail", "", 404)

		mediaResp := f.call("alice", "GET", "files/"+id+"/media", "", 200)
		var parsed struct {
			Data struct {
				Title    string `json:"title"`
				HasCover bool   `json:"has_cover"`
			} `json:"data"`
		}
		if err := json.Unmarshal(mediaResp.Body.Bytes(), &parsed); err != nil {
			t.Fatalf("unmarshal media: %v", err)
		}
		if parsed.Data.Title != "No Cover Track" || parsed.Data.HasCover {
			t.Fatalf("unexpected metadata for no-cover audio: %+v", parsed.Data)
		}
	})

	t.Run("Image thumbnail ETag Cache-Control and 304 Not Modified", func(t *testing.T) {
		rawPNG := syntheticCoverPNG(t, 480, 320)
		id := f.put("root", "photo.png", rawPNG)

		first := f.call("alice", "GET", "files/"+id+"/thumbnail", "", 200)
		etag := first.Header().Get("ETag")
		if etag == "" || !bytes.HasPrefix([]byte(etag), []byte(`"thumb-`)) {
			t.Fatalf("unexpected thumbnail ETag: %q", etag)
		}
		if cc := first.Header().Get("Cache-Control"); cc != "private, max-age=86400" {
			t.Fatalf("Cache-Control = %q, want private, max-age=86400", cc)
		}
		if first.Body.Len() == 0 {
			t.Fatal("expected non-empty thumbnail body")
		}

		// Exact, weak, and wildcard If-None-Match return 304 with empty body.
		for _, inm := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
			notMod := f.call("alice", "GET", "files/"+id+"/thumbnail", "", 304, "If-None-Match", inm)
			if notMod.Body.Len() != 0 {
				t.Fatalf("If-None-Match=%q returned body len=%d", inm, notMod.Body.Len())
			}
			if notMod.Header().Get("ETag") != etag || notMod.Header().Get("Cache-Control") != "private, max-age=86400" {
				t.Fatalf("304 headers mismatch: ETag=%q Cache-Control=%q", notMod.Header().Get("ETag"), notMod.Header().Get("Cache-Control"))
			}
		}

		// Mismatched If-None-Match returns 200 with full JPEG.
		miss := f.call("alice", "GET", "files/"+id+"/thumbnail", "", 200, "If-None-Match", `"thumb-stale"`)
		if miss.Body.Len() == 0 || miss.Header().Get("ETag") != etag {
			t.Fatalf("mismatched If-None-Match: len=%d etag=%q", miss.Body.Len(), miss.Header().Get("ETag"))
		}
	})

	t.Run("Legacy cached audio row without thumbnail backfills embedded cover", func(t *testing.T) {
		coverPNG := syntheticCoverPNG(t, 400, 400)
		mp3 := buildSyntheticMP3WithID3v23("Legacy Song", "Legacy Artist", "Legacy Album", "image/png", coverPNG)
		id := f.put("root", "legacy-cover.mp3", mp3)

		var objID string
		if err := f.d.QueryRow(t.Context(), `SELECT object_id FROM nodes WHERE id=?`, id).Scan(&objID); err != nil {
			t.Fatalf("select object_id: %v", err)
		}
		if _, err := f.d.Exec(t.Context(), `INSERT INTO file_media(object_id,metadata_json,thumbnail) VALUES(?,?,NULL)`, objID, `{"format":"mp3","channels":2,"sample_rate":44100}`); err != nil {
			t.Fatalf("seed legacy file_media: %v", err)
		}

		resp := f.call("alice", "GET", "files/"+id+"/thumbnail", "", 200)
		if resp.Header().Get("Content-Type") != "image/jpeg" || resp.Body.Len() == 0 {
			t.Fatalf("expected backfilled JPEG cover, got ct=%q len=%d", resp.Header().Get("Content-Type"), resp.Body.Len())
		}
		mediaResp := f.call("alice", "GET", "files/"+id+"/media", "", 200)
		var parsed struct {
			Data struct {
				Title    string `json:"title"`
				HasCover bool   `json:"has_cover"`
			} `json:"data"`
		}
		if err := json.Unmarshal(mediaResp.Body.Bytes(), &parsed); err != nil {
			t.Fatalf("unmarshal media: %v", err)
		}
		if parsed.Data.Title != "Legacy Song" || !parsed.Data.HasCover {
			t.Fatalf("expected backfilled title and has_cover=true, got %+v", parsed.Data)
		}
	})
}
