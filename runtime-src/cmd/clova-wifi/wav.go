package main

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// promptRate, promptChannels and promptBits are the format every provisioning
// prompt must use. They match the client's own playback path (48 kHz stereo
// S16_LE) because plughw:0,0 does not resample: a prompt in another format is
// played at the wrong speed and sounds like a chipmunk.
const (
	promptRate     = 48000
	promptChannels = 2
	promptBits     = 16
)

type wavFormat struct {
	audioFormat uint16
	channels    uint16
	rate        uint32
	bits        uint16
	dataBytes   uint32
}

func (f wavFormat) playable() bool {
	return f.audioFormat == 1 && f.channels == promptChannels && f.rate == promptRate &&
		f.bits == promptBits && f.dataBytes > 0
}

// readWavFormat parses just enough of a RIFF/WAVE header to confirm the audio
// format. It walks the chunk list rather than assuming a 44 byte header,
// because the generated prompts carry a LIST/INFO chunk.
func readWavFormat(path string) (wavFormat, error) {
	var format wavFormat
	file, err := os.Open(path)
	if err != nil {
		return format, err
	}
	defer file.Close()
	header := make([]byte, 12)
	if _, err := io.ReadFull(file, header); err != nil {
		return format, err
	}
	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return format, errors.New("not a RIFF/WAVE file")
	}
	var chunk [8]byte
	for {
		if _, err := io.ReadFull(file, chunk[:]); err != nil {
			return format, errors.New("no fmt chunk")
		}
		size := binary.LittleEndian.Uint32(chunk[4:8])
		switch string(chunk[0:4]) {
		case "fmt ":
			if size < 16 || size > 64 {
				return format, errors.New("invalid fmt chunk")
			}
			body := make([]byte, size)
			if _, err := io.ReadFull(file, body); err != nil {
				return format, err
			}
			format.audioFormat = binary.LittleEndian.Uint16(body[0:2])
			format.channels = binary.LittleEndian.Uint16(body[2:4])
			format.rate = binary.LittleEndian.Uint32(body[4:8])
			format.bits = binary.LittleEndian.Uint16(body[14:16])
		case "data":
			format.dataBytes = size
			if format.rate != 0 {
				return format, nil
			}
			if _, err := file.Seek(int64(size), io.SeekCurrent); err != nil {
				return format, err
			}
			continue
		default:
			if _, err := file.Seek(int64(size), io.SeekCurrent); err != nil {
				return format, err
			}
		}
		if size%2 == 1 {
			if _, err := file.Seek(1, io.SeekCurrent); err != nil {
				return format, err
			}
		}
	}
}
