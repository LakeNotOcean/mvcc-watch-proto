package pass

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"os"

	"mvccwatch/internal/merkle"
)

const rowEntrySize = 24

// Row: строка снимка: id и хэш.
type Row struct {
	ID   int64
	Hash merkle.RowHash
}

// RowFileWriter: последовательная запись отсортированных (id, hash).
type RowFileWriter struct {
	f *os.File
	w *bufio.Writer
	n int64
}

// CreateRowFile: формат файла: 24 байта на строку (id BE8 + hash 16).
func CreateRowFile(path string) (*RowFileWriter, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("create row file: %w", err)
	}
	return &RowFileWriter{f: f, w: bufio.NewWriterSize(f, 1<<20)}, nil
}

// Write добавляет строку; вызовы должны идти по возрастанию id.
func (w *RowFileWriter) Write(id int64, h merkle.RowHash) error {
	var b [rowEntrySize]byte
	binary.BigEndian.PutUint64(b[:8], uint64(id))
	copy(b[8:], h[:])
	if _, err := w.w.Write(b[:]); err != nil {
		return fmt.Errorf("write row %d: %w", id, err)
	}
	w.n++
	return nil
}

// Rows: число записанных строк.
func (w *RowFileWriter) Rows() int64 { return w.n }

// Close сбрасывает буфер и закрывает файл.
func (w *RowFileWriter) Close() error {
	if err := w.w.Flush(); err != nil {
		_ = w.f.Close()
		return fmt.Errorf("flush row file: %w", err)
	}
	if err := w.f.Close(); err != nil {
		return fmt.Errorf("close row file: %w", err)
	}
	return nil
}

// RowFile: чтение снимка: бинарный поиск и диапазоны без загрузки в память.
type RowFile struct {
	f *os.File
	n int64
}

// OpenRowFile открывает файл, созданный RowFileWriter.
func OpenRowFile(path string) (*RowFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open row file: %w", err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat row file: %w", err)
	}
	if fi.Size()%rowEntrySize != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("row file size %d not multiple of %d", fi.Size(), rowEntrySize)
	}
	return &RowFile{f: f, n: fi.Size() / rowEntrySize}, nil
}

func (r *RowFile) readAt(i int64) (Row, error) {
	var b [rowEntrySize]byte
	if _, err := r.f.ReadAt(b[:], i*rowEntrySize); err != nil {
		return Row{}, fmt.Errorf("read entry %d: %w", i, err)
	}
	var row Row
	row.ID = int64(binary.BigEndian.Uint64(b[:8]))
	copy(row.Hash[:], b[8:])
	return row, nil
}

// lowerBound: индекс первой записи с id >= заданного.
func (r *RowFile) lowerBound(id int64) (int64, error) {
	lo, hi := int64(0), r.n
	for lo < hi {
		mid := (lo + hi) / 2
		row, err := r.readAt(mid)
		if err != nil {
			return 0, err
		}
		if row.ID < id {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo, nil
}

// Lookup ищет id бинарным поиском.
func (r *RowFile) Lookup(id int64) (merkle.RowHash, bool, error) {
	i, err := r.lowerBound(id)
	if err != nil {
		return merkle.RowHash{}, false, err
	}
	if i >= r.n {
		return merkle.RowHash{}, false, nil
	}
	row, err := r.readAt(i)
	if err != nil {
		return merkle.RowHash{}, false, err
	}
	if row.ID != id {
		return merkle.RowHash{}, false, nil
	}
	return row.Hash, true, nil
}

// Range: строки с lo <= id <= hi по порядку.
func (r *RowFile) Range(lo, hi int64) ([]Row, error) {
	start, err := r.lowerBound(lo)
	if err != nil {
		return nil, err
	}
	const chunk = 1024
	buf := make([]byte, chunk*rowEntrySize)
	var out []Row
	for i := start; i < r.n; {
		n := int64(chunk)
		if r.n-i < n {
			n = r.n - i
		}
		if _, err := r.f.ReadAt(buf[:n*rowEntrySize], i*rowEntrySize); err != nil {
			return nil, fmt.Errorf("read range at %d: %w", i, err)
		}
		for k := int64(0); k < n; k++ {
			off := k * rowEntrySize
			id := int64(binary.BigEndian.Uint64(buf[off : off+8]))
			if id > hi {
				return out, nil
			}
			var row Row
			row.ID = id
			copy(row.Hash[:], buf[off+8:off+rowEntrySize])
			out = append(out, row)
		}
		i += n
	}
	return out, nil
}

// Close закрывает файл.
func (r *RowFile) Close() error {
	if err := r.f.Close(); err != nil {
		return fmt.Errorf("close row file: %w", err)
	}
	return nil
}
