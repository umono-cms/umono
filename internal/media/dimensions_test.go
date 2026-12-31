package media

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"testing"
)

// webpChunk builds a single RIFF chunk: a four byte name, the little endian
// uint32 size, the payload and, when the payload length is odd, a single
// padding byte to keep the chunk two byte aligned.
func webpChunk(name string, size uint32, data []byte) []byte {
	chunk := make([]byte, 0, 8+len(data)+1)
	chunk = append(chunk, name...)
	var sizeBytes [4]byte
	binary.LittleEndian.PutUint32(sizeBytes[:], size)
	chunk = append(chunk, sizeBytes[:]...)
	chunk = append(chunk, data...)
	if len(data)%2 == 1 {
		chunk = append(chunk, 0)
	}
	return chunk
}

// webpFile assembles a RIFF/WEBP container around the given chunks. The RIFF
// size field holds the length of the payload that follows it, which is the
// "WEBP" magic followed by every chunk.
func webpFile(chunks ...[]byte) []byte {
	total := 0
	for _, chunk := range chunks {
		total += len(chunk)
	}

	file := make([]byte, 0, 12+total)
	file = append(file, "RIFF"...)
	var sizeBytes [4]byte
	binary.LittleEndian.PutUint32(sizeBytes[:], uint32(4+total))
	file = append(file, sizeBytes[:]...)
	file = append(file, "WEBP"...)
	for _, chunk := range chunks {
		file = append(file, chunk...)
	}
	return file
}

// vp8Data builds the leading bytes of a lossy "VP8 " chunk for the given
// dimensions. The decoder expects the key frame start code at offset 3 and
// the 14 bit width and height at offsets 6 and 8.
func vp8Data(width, height int) []byte {
	data := make([]byte, 10)
	data[3], data[4], data[5] = 0x9d, 0x01, 0x2a
	binary.LittleEndian.PutUint16(data[6:8], uint16(width))
	binary.LittleEndian.PutUint16(data[8:10], uint16(height))
	return data
}

// vp8lData builds the leading bytes of a lossless "VP8L" chunk for the given
// dimensions. The decoder expects the signature byte followed by a 32 bit
// little endian value holding the width minus one and the height minus one.
func vp8lData(width, height int) []byte {
	bits := uint32(width-1) | uint32(height-1)<<14
	data := make([]byte, 5)
	data[0] = 0x2f
	binary.LittleEndian.PutUint32(data[1:5], bits)
	return data
}

// vp8xData builds the leading bytes of an extended "VP8X" chunk for the given
// dimensions. The decoder expects the width minus one and the height minus one
// as 24 bit little endian values at offsets 4 and 7.
func vp8xData(width, height int) []byte {
	data := make([]byte, 10)
	data[4], data[5], data[6] = byte(width-1), byte((width-1)>>8), byte((width-1)>>16)
	data[7], data[8], data[9] = byte(height-1), byte((height-1)>>8), byte((height-1)>>16)
	return data
}

func TestWebPDimensions(t *testing.T) {
	t.Parallel()

	const width, height = 640, 360

	cases := []struct {
		name   string
		chunk  string
		header []byte
	}{
		{name: "VP8", chunk: "VP8 ", header: vp8Data(width, height)},
		{name: "VP8L", chunk: "VP8L", header: vp8lData(width, height)},
		{name: "VP8X", chunk: "VP8X", header: vp8xData(width, height)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// The dimension chunk on its own.
			file := webpFile(webpChunk(tc.chunk, uint32(len(tc.header)), tc.header))
			gotWidth, gotHeight, err := DimensionsFromReader("image/webp", bytes.NewReader(file))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotWidth != width || gotHeight != height {
				t.Fatalf("got %dx%d, want %dx%d", gotWidth, gotHeight, width, height)
			}

			// The dimension chunk preceded by an unknown chunk.
			withJunk := webpFile(
				webpChunk("JUNK", 5, []byte{0x01, 0x02, 0x03, 0x04, 0x05}),
				webpChunk(tc.chunk, uint32(len(tc.header)), tc.header),
			)
			gotWidth, gotHeight, err = DimensionsFromReader("image/webp", bytes.NewReader(withJunk))
			if err != nil {
				t.Fatalf("unexpected error with leading junk chunk: %v", err)
			}
			if gotWidth != width || gotHeight != height {
				t.Fatalf("got %dx%d, want %dx%d", gotWidth, gotHeight, width, height)
			}

			// The dimension chunk carrying extra payload after its header data.
			padded := append(append([]byte{}, tc.header...), make([]byte, 20001)...)
			withExtra := webpFile(webpChunk(tc.chunk, uint32(len(padded)), padded))
			gotWidth, gotHeight, err = DimensionsFromReader("image/webp", bytes.NewReader(withExtra))
			if err != nil {
				t.Fatalf("unexpected error with oversized chunk: %v", err)
			}
			if gotWidth != width || gotHeight != height {
				t.Fatalf("got %dx%d, want %dx%d", gotWidth, gotHeight, width, height)
			}
		})
	}
}

func TestWebPDimensionsTruncated(t *testing.T) {
	t.Parallel()

	const width, height = 640, 360

	cases := []struct {
		name   string
		chunk  string
		header []byte
	}{
		{name: "VP8", chunk: "VP8 ", header: vp8Data(width, height)},
		{name: "VP8L", chunk: "VP8L", header: vp8lData(width, height)},
		{name: "VP8X", chunk: "VP8X", header: vp8xData(width, height)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			padded := append(append([]byte{}, tc.header...), make([]byte, 100)...)
			file := webpFile(webpChunk(tc.chunk, uint32(len(padded)), padded))

			for length := 0; length < len(file); length++ {
				truncated := file[:length]
				_, _, err := DimensionsFromReader("image/webp", bytes.NewReader(truncated))
				if err == nil {
					t.Fatalf("expected error for file truncated to %d bytes", length)
				}
			}
		})
	}
}

func TestWebPDimensionsHugeChunkSize(t *testing.T) {
	// Not parallel: TotalAlloc counts the whole process, so a parallel test would be counted too.

	// A RIFF header followed by a chunk header whose declared size is the
	// maximum uint32, with no payload behind it.
	hugeChunkFile := func(chunkType string) []byte {
		file := make([]byte, 0, 20)
		file = append(file, "RIFF"...)
		var sizeBytes [4]byte
		binary.LittleEndian.PutUint32(sizeBytes[:], 12)
		file = append(file, sizeBytes[:]...)
		file = append(file, "WEBP"...)
		file = append(file, chunkType...)
		binary.LittleEndian.PutUint32(sizeBytes[:], 0xFFFFFFFF)
		file = append(file, sizeBytes[:]...)
		return file
	}

	// The same header followed by the ten payload bytes of a VP8X chunk.
	hugeVP8XFile := func() []byte {
		file := hugeChunkFile("VP8X")
		return append(file, vp8xData(640, 360)...)
	}

	cases := []struct {
		name string
		file []byte
	}{
		{name: "VP8", file: hugeChunkFile("VP8 ")},
		{name: "VP8L", file: hugeChunkFile("VP8L")},
		{name: "VP8X", file: hugeChunkFile("VP8X")},
		{name: "JUNK", file: hugeChunkFile("JUNK")},
		{name: "VP8X with payload", file: hugeVP8XFile()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)

			_, _, err := DimensionsFromReader("image/webp", bytes.NewReader(tc.file))

			runtime.ReadMemStats(&after)

			if err == nil {
				t.Fatalf("expected error for chunk with huge declared size")
			}
			if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 64*1024 {
				t.Fatalf("allocated %d bytes, want at most %d", allocated, 64*1024)
			}
		})
	}
}
