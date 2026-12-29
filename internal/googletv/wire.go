package googletv

import (
	"encoding/binary"
	"errors"
	"io"
)

// The little of protobuf that two small protocols need: numbers and bytes, one after another, each with its field number.
// https://protobuf.dev/programming-guides/encoding/

var errWire = errors.New("not a protobuf message")

// maxMessage is far above anything a TV sends. A length above it is taken for garbage.
const maxMessage = 64 << 10

type field struct {
	number int
	value  uint64 // for numbers
	bytes  []byte // for texts and messages; nil for numbers
}

type fields []field

// decode reads one message. Kinds of field that no message here uses (fixed size) are passed over.
func decode(raw []byte) (fields, error) {
	var out fields
	for len(raw) > 0 {
		tag, n := binary.Uvarint(raw)
		if n <= 0 || tag>>3 == 0 || tag>>3 > 1<<29-1 {
			return nil, errWire
		}
		raw = raw[n:]
		f := field{number: int(tag >> 3)}
		skip := 0
		switch tag & 7 {
		case 0:
			if f.value, n = binary.Uvarint(raw); n <= 0 {
				return nil, errWire
			}
			raw = raw[n:]
		case 2:
			length, n := binary.Uvarint(raw)
			if n <= 0 || length > uint64(len(raw)-n) {
				return nil, errWire
			}
			f.bytes = raw[n : n+int(length) : n+int(length)]
			raw = raw[n+int(length):]
		case 1:
			skip = 8
		case 5:
			skip = 4
		default:
			return nil, errWire
		}
		if skip > 0 {
			if len(raw) < skip {
				return nil, errWire
			}
			raw = raw[skip:]
			continue
		}
		out = append(out, f)
	}
	return out, nil
}

// last is the one that counts when a field comes more than once, as protobuf says.
func (fs fields) last(number int) (field, bool) {
	for i := len(fs) - 1; i >= 0; i-- {
		if fs[i].number == number {
			return fs[i], true
		}
	}
	return field{}, false
}

func (fs fields) has(number int) bool {
	_, ok := fs.last(number)
	return ok
}

func (fs fields) number(number int) uint64 {
	f, _ := fs.last(number)
	return f.value
}

func (fs fields) text(number int) string {
	f, _ := fs.last(number)
	return string(f.bytes)
}

// message is the message inside the field. ok is false when it is not there or is not one.
func (fs fields) message(number int) (inner fields, ok bool) {
	f, ok := fs.last(number)
	if !ok || f.bytes == nil {
		return nil, false
	}
	inner, err := decode(f.bytes)
	return inner, err == nil
}

func putNumber(to []byte, number int, value uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(to, uint64(number)<<3), value)
}

func putBytes(to []byte, number int, value []byte) []byte {
	to = binary.AppendUvarint(to, uint64(number)<<3|2)
	return append(binary.AppendUvarint(to, uint64(len(value))), value...)
}

func putText(to []byte, number int, value string) []byte { return putBytes(to, number, []byte(value)) }

// writeMessage puts the length in front, as both protocols do.
func writeMessage(w io.Writer, raw []byte) error {
	_, err := w.Write(append(binary.AppendUvarint(nil, uint64(len(raw))), raw...))
	return err
}

type byteReader interface {
	io.Reader
	io.ByteReader
}

func readMessage(r byteReader) ([]byte, error) {
	length := 0
	for shift := 0; ; shift += 7 {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if length |= int(b&0x7f) << shift; length > maxMessage || shift > 14 {
			return nil, errWire
		}
		if b < 0x80 {
			break
		}
	}
	raw := make([]byte, length)
	if _, err := io.ReadFull(r, raw); err != nil {
		return nil, err
	}
	return raw, nil
}
