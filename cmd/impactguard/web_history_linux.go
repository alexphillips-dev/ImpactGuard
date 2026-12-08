package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/alexphillips-dev/ImpactGuard/internal/history"
)

func openWebHistoryInput(dir, route, rawQuery string) ([]io.Reader, func(), int) {
	ids, ok := historyIDs(route, rawQuery)
	if !ok {
		return nil, nil, http.StatusBadRequest
	}
	if err := runtimeDirectory(dir, false); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, http.StatusServiceUnavailable
	}
	inputs, unavailable, err := history.NewStore(filepath.Join(dir, "history")).OpenInputs(ids...)
	if errors.Is(err, os.ErrNotExist) && len(ids) != 0 {
		return nil, nil, http.StatusNotFound
	}
	if err != nil {
		return nil, nil, http.StatusServiceUnavailable
	}
	readers := make([]io.Reader, 0, 1+len(inputs)*2)
	header := binary.BigEndian.AppendUint32(nil, uint32(len(inputs)))
	header = binary.BigEndian.AppendUint32(header, uint32(unavailable))
	readers = append(readers, bytes.NewReader(header))
	for _, input := range inputs {
		frame := binary.BigEndian.AppendUint32([]byte(input.ID), uint32(input.Size))
		readers = append(readers, bytes.NewReader(frame), io.LimitReader(input.File, input.Size))
	}
	closeInputs := func() {
		for _, input := range inputs {
			input.File.Close()
		}
	}
	return readers, closeInputs, http.StatusOK
}
