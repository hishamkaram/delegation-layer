//go:build darwin

package procargs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
)

func Contains(data []byte, expected string) (bool, error) {
	offset, err := environmentOffset(data, expected)
	if err != nil {
		return false, err
	}
	return entryContains(data, offset, expected)
}

func environmentOffset(data []byte, expected string) (int, error) {
	const argumentCountSize = 4
	if len(data) < argumentCountSize || expected == "" || strings.IndexByte(expected, 0) >= 0 {
		return 0, errors.New("darwin procargs record is malformed")
	}
	argumentCount := int(int32(binary.LittleEndian.Uint32(data[:argumentCountSize])))
	if argumentCount < 0 || argumentCount > len(data)-argumentCountSize {
		return 0, errors.New("darwin procargs argument count is invalid")
	}
	offset, err := skipValue(data, argumentCountSize)
	if err != nil {
		return 0, errors.New("darwin procargs executable path is unterminated")
	}
	offset = skipNulls(data, offset)
	for argument := 0; argument < argumentCount; argument++ {
		offset, err = skipValue(data, offset)
		if err != nil {
			return 0, errors.New("darwin procargs argument is unterminated")
		}
	}
	return skipNulls(data, offset), nil
}

func entryContains(data []byte, offset int, expected string) (bool, error) {
	for offset < len(data) {
		end := bytes.IndexByte(data[offset:], 0)
		if end < 0 {
			return false, errors.New("darwin procargs environment is unterminated")
		}
		if string(data[offset:offset+end]) == expected {
			return true, nil
		}
		offset = skipNulls(data, offset+end+1)
	}
	return false, nil
}

func skipValue(data []byte, offset int) (int, error) {
	end := bytes.IndexByte(data[offset:], 0)
	if end < 0 {
		return 0, errors.New("darwin procargs value is unterminated")
	}
	return offset + end + 1, nil
}

func skipNulls(data []byte, offset int) int {
	for offset < len(data) && data[offset] == 0 {
		offset++
	}
	return offset
}
