package imageprocessing

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image/gif"
	"image/jpeg"
	"image/png"
)

// The readers in this file inspect only container headers. Upload analysis and
// client-rendition validation run in the server process, so they must never
// reach a pixel decoder: AVIF decoding would load a WASM runtime that stays
// resident for the life of the process.

// maxContainerTableBytes bounds the AVIF property-association table, the one
// table that is read whole.
const maxContainerTableBytes = windowBytes

// headerConfig returns stored (pre-orientation) dimensions and whether the
// display orientation swaps width and height.
func headerConfig(data section, mimeType string) (width, height int, swapsAxes bool, err error) {
	switch mimeType {
	case "image/jpeg":
		config, err := jpeg.DecodeConfig(data.reader())
		if err != nil {
			return 0, 0, false, err
		}
		return config.Width, config.Height, orientationSwapsAxes(jpegOrientation(data)), nil
	case "image/png":
		config, err := png.DecodeConfig(data.reader())
		if err != nil {
			return 0, 0, false, err
		}
		return config.Width, config.Height, false, nil
	case "image/gif":
		config, err := gif.DecodeConfig(data.reader())
		if err != nil {
			return 0, 0, false, err
		}
		return config.Width, config.Height, false, nil
	case "image/webp":
		width, height, err := webpDimensions(data)
		if err != nil {
			return 0, 0, false, err
		}
		return width, height, orientationSwapsAxes(webpOrientation(data)), nil
	case "image/avif":
		props, err := avifPrimaryProperties(data)
		if err != nil {
			return 0, 0, false, err
		}
		return props.width, props.height, props.quarterTurn, nil
	default:
		return 0, 0, false, ErrUnsupported
	}
}

// orientationSwapsAxes reports whether an EXIF orientation transposes the
// image. Orientations 2-4 only flip or rotate by 180 degrees.
func orientationSwapsAxes(orientation int) bool {
	return orientation >= 5 && orientation <= 8
}

const exifPrefix = "Exif\x00\x00"

// jpegOrientation reads the EXIF orientation from the APP1 segments that
// precede the first scan. It returns 1 when the tag is absent or malformed.
func jpegOrientation(data section) int {
	if !data.hasPrefix("\xff\xd8") {
		return 1
	}
	for pos := int64(2); ; {
		header, ok := data.bytes(pos, 4)
		if !ok || header[0] != 0xff {
			return 1
		}
		marker := header[1]
		if marker == 0xff {
			pos++
			continue
		}
		if marker == 0xda || marker == 0xd9 {
			return 1
		}
		if marker == 0x01 || (marker >= 0xd0 && marker <= 0xd7) {
			pos += 2
			continue
		}
		length := int64(binary.BigEndian.Uint16(header[2:4]))
		if length < 2 || pos+2+length > data.size {
			return 1
		}
		payload := data.sub(pos+4, length-2)
		if marker == 0xe1 && payload.hasPrefix(exifPrefix) {
			return tiffOrientation(payload.sub(int64(len(exifPrefix)), payload.size-int64(len(exifPrefix))))
		}
		pos += 2 + length
	}
}

// webpOrientation reads the orientation from a WebP EXIF chunk. Some writers
// keep the JPEG-style "Exif\0\0" prefix, so both layouts are accepted.
func webpOrientation(data section) int {
	orientation := 1
	_ = walkWebPChunks(data, func(name string, payload section) bool {
		if name != "EXIF" {
			return true
		}
		if payload.hasPrefix(exifPrefix) {
			payload = payload.sub(int64(len(exifPrefix)), payload.size-int64(len(exifPrefix)))
		}
		orientation = tiffOrientation(payload)
		return false
	})
	return orientation
}

// tiffOrientation reads tag 0x0112 from the first IFD of a TIFF structure.
func tiffOrientation(tiff section) int {
	header, ok := tiff.bytes(0, 8)
	if !ok {
		return 1
	}
	var order binary.ByteOrder
	switch string(header[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	if order.Uint16(header[2:4]) != 42 {
		return 1
	}
	ifd := int64(order.Uint32(header[4:8]))
	count, ok := tiff.bytes(ifd, 2)
	if !ok {
		return 1
	}
	entries := int64(order.Uint16(count))
	for i := int64(0); i < entries; i++ {
		entry, ok := tiff.bytes(ifd+2+i*12, 12)
		if !ok {
			return 1
		}
		if order.Uint16(entry[:2]) != 0x0112 {
			continue
		}
		// SHORT, count 1: the value sits in the first two bytes of the field.
		if order.Uint16(entry[2:4]) != 3 || order.Uint32(entry[4:8]) != 1 {
			return 1
		}
		value := int(order.Uint16(entry[8:10]))
		if value < 1 || value > 8 {
			return 1
		}
		return value
	}
	return 1
}

// walkWebPChunks visits RIFF chunks after the WebP header until visit returns
// false. It rejects a container whose declared or chunk sizes are inconsistent.
func walkWebPChunks(data section, visit func(name string, payload section) bool) error {
	header, ok := data.bytes(0, 12)
	if !ok || string(header[:4]) != "RIFF" || string(header[8:12]) != "WEBP" ||
		int64(binary.LittleEndian.Uint32(header[4:8]))+8 != data.size {
		return errors.New("invalid WebP container")
	}
	for pos := int64(12); pos < data.size; {
		chunk, ok := data.bytes(pos, 8)
		if !ok {
			return errors.New("truncated WebP chunk")
		}
		name := string(chunk[:4])
		size := int64(binary.LittleEndian.Uint32(chunk[4:8]))
		padded := size + size%2
		if padded+8 > data.size-pos {
			return errors.New("invalid WebP chunk length")
		}
		if !visit(name, data.sub(pos+8, size)) {
			return nil
		}
		pos += 8 + padded
	}
	return nil
}

// webpDimensions reads the canvas size from the first WebP chunk, which is
// VP8X for extended files or the VP8/VP8L bitstream header for simple ones.
func webpDimensions(data section) (int, int, error) {
	width, height := 0, 0
	var parseErr error
	if err := walkWebPChunks(data, func(name string, payload section) bool {
		switch name {
		case "VP8X":
			header, ok := payload.bytes(0, 10)
			if !ok {
				parseErr = errors.New("invalid WebP VP8X header")
				return false
			}
			width = 1 + int(uint32(header[4])|uint32(header[5])<<8|uint32(header[6])<<16)
			height = 1 + int(uint32(header[7])|uint32(header[8])<<8|uint32(header[9])<<16)
		case "VP8 ":
			header, ok := payload.bytes(0, 10)
			if !ok || header[3] != 0x9d || header[4] != 0x01 || header[5] != 0x2a {
				parseErr = errors.New("invalid WebP VP8 header")
				return false
			}
			width = int(binary.LittleEndian.Uint16(header[6:8]) & 0x3fff)
			height = int(binary.LittleEndian.Uint16(header[8:10]) & 0x3fff)
		case "VP8L":
			header, ok := payload.bytes(0, 5)
			if !ok || header[0] != 0x2f {
				parseErr = errors.New("invalid WebP VP8L header")
				return false
			}
			bits := binary.LittleEndian.Uint32(header[1:5])
			width = 1 + int(bits&0x3fff)
			height = 1 + int((bits>>14)&0x3fff)
		default:
			parseErr = errors.New("WebP does not start with an image header")
		}
		return false
	}); err != nil {
		return 0, 0, err
	}
	if parseErr != nil {
		return 0, 0, parseErr
	}
	if width <= 0 || height <= 0 {
		return 0, 0, errors.New("invalid WebP dimensions")
	}
	return width, height, nil
}

type avifProperties struct {
	width, height int
	// quarterTurn is true when irot rotates by 90 or 270 degrees.
	quarterTurn bool
}

// avifPrimaryProperties reads the primary item's ispe and irot properties via
// pitm and ipma. When ipma has no entry for the primary item, every property is
// considered, matching how libavif-based decoders fall back.
func avifPrimaryProperties(data section) (avifProperties, error) {
	var meta section
	if err := walkAVIFBoxes(data, func(name string, payload section) {
		if name == "meta" && meta.source == nil {
			meta = payload
		}
	}); err != nil {
		return avifProperties{}, err
	}
	if meta.size < 4 {
		return avifProperties{}, errors.New("AVIF has no meta box")
	}
	var pitm, iprp section
	if err := walkAVIFBoxes(meta.sub(4, meta.size-4), func(name string, payload section) {
		switch name {
		case "pitm":
			pitm = payload
		case "iprp":
			iprp = payload
		}
	}); err != nil {
		return avifProperties{}, err
	}
	var ipco, ipma section
	if err := walkAVIFBoxes(iprp, func(name string, payload section) {
		switch name {
		case "ipco":
			ipco = payload
		case "ipma":
			ipma = payload
		}
	}); err != nil {
		return avifProperties{}, err
	}
	type property struct {
		name    string
		payload section
	}
	var properties []property
	if err := walkAVIFBoxes(ipco, func(name string, payload section) {
		properties = append(properties, property{name: name, payload: payload})
	}); err != nil {
		return avifProperties{}, err
	}

	if ipma.size > maxContainerTableBytes {
		return avifProperties{}, errors.New("AVIF property table is too large")
	}
	primaryItem := avifPrimaryItem(pitm)
	associations, _ := ipma.bytes(0, int(ipma.size))
	indices := avifPrimaryPropertyIndices(associations, primaryItem)
	if len(indices) == 0 {
		for i := range properties {
			indices = append(indices, i+1)
		}
	}
	props := avifProperties{}
	for _, index := range indices {
		if index < 1 || index > len(properties) {
			continue
		}
		prop := properties[index-1]
		switch prop.name {
		case "ispe":
			if payload, ok := prop.payload.bytes(0, 12); ok {
				props.width = int(binary.BigEndian.Uint32(payload[4:8]))
				props.height = int(binary.BigEndian.Uint32(payload[8:12]))
			}
		case "irot":
			if payload, ok := prop.payload.bytes(0, 1); ok {
				angle := payload[0] & 0x3
				props.quarterTurn = angle == 1 || angle == 3
			}
		}
	}
	if props.width <= 0 || props.height <= 0 {
		return avifProperties{}, errors.New("AVIF primary item has no dimensions")
	}
	return props, nil
}

func avifPrimaryItem(pitm section) int {
	header, ok := pitm.bytes(0, 6)
	if !ok {
		return -1
	}
	if header[0] == 0 {
		return int(binary.BigEndian.Uint16(header[4:6]))
	}
	header, ok = pitm.bytes(0, 8)
	if !ok {
		return -1
	}
	return int(binary.BigEndian.Uint32(header[4:8]))
}

func avifPrimaryPropertyIndices(ipma []byte, item int) []int {
	if item < 0 || len(ipma) < 8 {
		return nil
	}
	version, flags := ipma[0], ipma[3]
	entries := binary.BigEndian.Uint32(ipma[4:8])
	pos := 8
	for i := uint32(0); i < entries; i++ {
		var id int
		if version < 1 {
			if pos+2 > len(ipma) {
				return nil
			}
			id = int(binary.BigEndian.Uint16(ipma[pos : pos+2]))
			pos += 2
		} else {
			if pos+4 > len(ipma) {
				return nil
			}
			id = int(binary.BigEndian.Uint32(ipma[pos : pos+4]))
			pos += 4
		}
		if pos >= len(ipma) {
			return nil
		}
		count := int(ipma[pos])
		pos++
		indices := make([]int, 0, count)
		for j := 0; j < count; j++ {
			if flags&1 != 0 {
				if pos+2 > len(ipma) {
					return nil
				}
				indices = append(indices, int(binary.BigEndian.Uint16(ipma[pos:pos+2])&0x7fff))
				pos += 2
			} else {
				if pos >= len(ipma) {
					return nil
				}
				indices = append(indices, int(ipma[pos]&0x7f))
				pos++
			}
		}
		if id == item {
			return indices
		}
	}
	return nil
}

// validateContainer checks container structure without decompressing pixels.
// Corrupt pixel data surfaces later, when a rendition is produced.
func validateContainer(data section, mimeType string) error {
	switch mimeType {
	case "image/png":
		return validatePNGChunks(data)
	case "image/jpeg":
		_, err := jpeg.DecodeConfig(data.reader())
		return err
	case "image/gif":
		_, err := inspectGIF(data)
		return err
	case "image/webp":
		return validateWebPChunks(data)
	case "image/avif":
		return validateAVIFBoxes(data)
	default:
		return ErrUnsupported
	}
}

const pngSignature = "\x89PNG\r\n\x1a\n"

func validatePNGChunks(data section) error {
	if !data.hasPrefix(pngSignature) {
		return errors.New("invalid PNG signature")
	}
	seenIHDR, seenIDAT, idatEnded, seenIEND := false, false, false, false
	for pos := int64(len(pngSignature)); pos < data.size; {
		header, ok := data.bytes(pos, 8)
		if !ok || pos+12 > data.size {
			return errors.New("truncated PNG chunk")
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		if size+12 > data.size-pos {
			return errors.New("invalid PNG chunk length")
		}
		end := pos + 12 + size
		name := string(header[4:8])
		checksum, ok := sectionCRC(data.sub(pos+4, 4+size))
		if !ok {
			return errors.New("truncated PNG chunk")
		}
		stored, ok := data.bytes(end-4, 4)
		if !ok || binary.BigEndian.Uint32(stored) != checksum {
			return errors.New("invalid PNG " + name + " checksum")
		}
		switch name {
		case "IHDR":
			if pos != int64(len(pngSignature)) || seenIHDR || size != 13 {
				return errors.New("invalid PNG header")
			}
			seenIHDR = true
		case "IDAT":
			if !seenIHDR || seenIEND || idatEnded {
				return errors.New("invalid PNG image data order")
			}
			if size > 0 {
				seenIDAT = true
			}
		case "IEND":
			if size != 0 || !seenIDAT || end != data.size {
				return errors.New("invalid PNG end chunk")
			}
			seenIEND = true
		default:
			if seenIDAT {
				idatEnded = true
			}
		}
		pos = end
	}
	if !seenIHDR || !seenIEND {
		return errors.New("incomplete PNG structure")
	}
	return nil
}

// sectionCRC checksums a section one window at a time.
func sectionCRC(data section) (uint32, bool) {
	checksum := uint32(0)
	for pos := int64(0); pos < data.size; {
		part, ok := data.bytes(pos, int(min(windowBytes, data.size-pos)))
		if !ok {
			return 0, false
		}
		checksum = crc32.Update(checksum, crc32.IEEETable, part)
		pos += int64(len(part))
	}
	return checksum, true
}

func validateWebPChunks(data section) error {
	seenImageData, animated, frameCount := false, false, 0
	if err := walkWebPChunks(data, func(name string, payload section) bool {
		switch name {
		case "VP8 ", "VP8L":
			seenImageData = seenImageData || payload.size > 0
		case "ANIM":
			animated = true
		case "ANMF":
			if payload.size > 16 {
				animated, seenImageData = true, true
				frameCount++
			}
		}
		return true
	}); err != nil {
		return err
	}
	if !seenImageData {
		return errors.New("WebP has no image data")
	}
	if animated && frameCount == 0 {
		return errors.New("animated WebP has no frames")
	}
	return nil
}

func validateAVIFBoxes(data section) error {
	seenFTYP, seenMeta, seenMDAT, invalidFTYP := false, false, false, false
	if err := walkAVIFBoxes(data, func(name string, payload section) {
		switch name {
		case "ftyp":
			seenFTYP = true
			invalidFTYP = invalidFTYP || payload.size < 8 || (payload.size-8)%4 != 0
		case "meta":
			seenMeta = true
		case "mdat":
			seenMDAT = payload.size > 0
		}
	}); err != nil {
		return err
	}
	if invalidFTYP {
		return errors.New("invalid AVIF file-type box")
	}
	if !seenFTYP || !seenMeta || !seenMDAT {
		return errors.New("incomplete AVIF structure")
	}
	return nil
}
