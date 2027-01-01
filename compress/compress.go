// Package compress provides tools for compressing and decompressing data using deflate and gzip
package compress

import (
	"bytes"
	"compress/zlib"
	"io"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/go-pantheon/fabrica-util/errors"
)

const maxPooledBufferCap = 64 << 10

func putBuffer(buf *bytes.Buffer) {
	if buf == nil {
		return
	}
	buf.Reset()
	if buf.Cap() <= maxPooledBufferCap {
		bufferPool.Put(buf)
	}
}

var (
	defaultWeakThreshold   = &atomic.Int64{}
	defaultStrongThreshold = &atomic.Int64{}
	defaultWeakLevel       = zlib.BestSpeed
	defaultStrongLevel     = zlib.DefaultCompression
)

var (
	bufferPool = sync.Pool{
		New: func() any {
			return new(bytes.Buffer)
		},
	}
	once = sync.Once{}
)

func init() {
	defaultWeakThreshold.Store(10 << 10)    // 10KB
	defaultStrongThreshold.Store(512 << 10) // 512KB
}

// Init init compress params
// weak: weak compress threshold, compress when data length is greater than this value
// strong: strong compress threshold, use higher compression rate when data length is greater than this value
func Init(weak, strong int64) {
	once.Do(func() {
		if weak > 0 && strong > 0 && weak < strong {
			defaultWeakThreshold.Store(weak)
			defaultStrongThreshold.Store(strong)
		}
	})
}

// Compress auto select compress strategy based on data length
// return compressed data, whether compression is performed, error info
func Compress(data []byte) (ret []byte, didCompress bool, err error) {
	dataLen := int64(len(data))
	if dataLen == 0 {
		return []byte{}, false, nil
	}

	weakThreshold := defaultWeakThreshold.Load()
	strongThreshold := defaultStrongThreshold.Load()

	if dataLen < weakThreshold {
		return data, false, nil
	}

	level := defaultWeakLevel
	if dataLen >= strongThreshold {
		level = defaultStrongLevel
	}

	if level < zlib.BestSpeed || level > zlib.BestCompression {
		level = zlib.DefaultCompression
	}

	buffer := bufferPool.Get().(*bytes.Buffer)
	defer putBuffer(buffer)

	writer, err := zlib.NewWriterLevel(buffer, level)
	if err != nil {
		return nil, false, errors.Wrapf(err, "create zlib writer failed (level %d)", level)
	}

	if _, err = writer.Write(data); err != nil {
		return nil, false, errors.Wrap(err, "write to compressor failed")
	}

	if err = writer.Close(); err != nil {
		return nil, false, errors.Wrap(err, "close compressor failed")
	}

	ret = slices.Clone(buffer.Bytes())
	didCompress = true

	return ret, didCompress, err
}

// Decompress decompress data
func Decompress(data []byte) (ret []byte, err error) {
	if len(data) == 0 {
		return []byte{}, nil
	}

	reader, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		err = errors.Wrap(err, "create zlib reader failed")

		return nil, err
	}

	buffer := bufferPool.Get().(*bytes.Buffer)
	defer putBuffer(buffer)

	if _, err = buffer.ReadFrom(reader); err != nil {
		err = errors.Wrap(err, "read from decompressor failed")

		return nil, err
	}

	if err = reader.Close(); err != nil {
		err = errors.Wrap(err, "close decompressor failed")

		return nil, err
	}

	ret = slices.Clone(buffer.Bytes())

	return ret, nil
}

// DecompressLimit decompresses zlib data while strictly bounding output to limit bytes.
func DecompressLimit(data []byte, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, errors.Errorf("decompress limit must be positive, got %d", limit)
	}
	if len(data) == 0 {
		return []byte{}, nil
	}

	reader, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, errors.Wrap(err, "create zlib reader failed")
	}

	out, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		_ = reader.Close()

		return nil, errors.Wrap(err, "read from decompressor failed")
	}

	if int64(len(out)) > limit {
		_ = reader.Close()

		return nil, errors.Errorf("decompressed payload exceeds limit %d bytes", limit)
	}

	if err = reader.Close(); err != nil {
		return nil, errors.Wrap(err, "close decompressor failed")
	}

	return out, nil
}
