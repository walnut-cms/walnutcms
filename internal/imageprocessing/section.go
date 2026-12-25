package imageprocessing

import (
	"bytes"
	"io"
)

// windowBytes is the only buffer container parsing needs: headers are read
// through it, and pixel data is skipped or checksummed in passing.
const windowBytes = 32 << 10

// byteSource reads an image through one reused window, so inspecting an
// upload costs the same memory whatever its size.
type byteSource struct {
	reader io.ReaderAt
	size   int64
	buffer []byte
	start  int64
	err    error
}

// at returns n bytes from offset. The slice is valid until the next call.
func (s *byteSource) at(offset int64, n int) ([]byte, bool) {
	if offset < 0 || n < 0 || n > windowBytes || offset > s.size-int64(n) {
		return nil, false
	}
	if offset < s.start || offset+int64(n) > s.start+int64(len(s.buffer)) {
		if s.buffer == nil {
			s.buffer = make([]byte, 0, min(int64(windowBytes), s.size))
		}
		window := s.buffer[:min(int64(cap(s.buffer)), s.size-offset)]
		if _, err := s.reader.ReadAt(window, offset); err != nil && err != io.EOF {
			s.err = err
			s.start, s.buffer = 0, s.buffer[:0]
			return nil, false
		}
		s.start, s.buffer = offset, window
	}
	from := offset - s.start
	return s.buffer[from : from+int64(n)], true
}

type section struct {
	source *byteSource
	offset int64
	size   int64
}

func newSection(reader io.ReaderAt, size int64) section {
	return section{source: &byteSource{reader: reader, size: size}, size: size}
}

func bytesSection(data []byte) section {
	return newSection(bytes.NewReader(data), int64(len(data)))
}

// bytes returns n bytes from offset within the section, or false when they
// are not all there. The slice is valid until the next read of the image.
func (s section) bytes(offset int64, n int) ([]byte, bool) {
	if s.source == nil || offset < 0 || offset > s.size-int64(n) {
		return nil, false
	}
	return s.source.at(s.offset+offset, n)
}

func (s section) hasPrefix(prefix string) bool {
	data, ok := s.bytes(0, len(prefix))
	return ok && string(data) == prefix
}

// sub narrows the section. Callers pass a range already checked against size.
func (s section) sub(offset, size int64) section {
	return section{source: s.source, offset: s.offset + offset, size: size}
}

func (s section) reader() io.Reader {
	return io.NewSectionReader(s.source.reader, s.offset, s.size)
}
