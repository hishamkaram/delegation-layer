//go:build darwin

package procargstest

import (
	"encoding/binary"
)

func Record(arguments, environment []string) []byte {
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, uint32(len(arguments)))
	data = append(data, []byte("/bin/provider")...)
	data = append(data, 0, 0)
	for _, argument := range arguments {
		data = append(data, []byte(argument)...)
		data = append(data, 0)
	}
	for _, entry := range environment {
		data = append(data, []byte(entry)...)
		data = append(data, 0)
	}
	return data
}

func WithTail(argumentCount int, tail string) []byte {
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, uint32(argumentCount))
	return append(data, []byte(tail)...)
}
