// package tiles - czytanie pojedynczych kafelków z pliku PMTiles v3 po stronie serwera.
//
// przeglądarka i apka dostają zwykłe kafelki /map/tiles/{wersja}/{z}/{x}/{y}.mvt zamiast zapytań Range
// do pliku 4,6 GB: jedno zapytanie na kafelek (bez pobierania katalogów) i długi cache, bo adres zawiera wersję mapy.
// specyfikacja: https://github.com/protomaps/PMTiles/blob/main/spec/v3/spec.md
package tiles

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
)

// kompresja (nagłówek PMTiles).
const (
	CompressionUnknown = 0
	CompressionNone    = 1
	CompressionGzip    = 2
)

const headerLen = 127

// header - potrzebna część nagłówka PMTiles v3.
type Header struct {
	RootOffset, RootLength uint64
	LeafOffset, LeafLength uint64
	DataOffset, DataLength uint64
	InternalCompression    uint8
	TileCompression        uint8
	TileType               uint8
	MinZoom, MaxZoom       uint8
	MinLon, MinLat         float64
	MaxLon, MaxLat         float64
}

type entry struct {
	id     uint64
	offset uint64
	length uint32
	run    uint32
}

// reader - otwarty plik PMTiles. bezpieczny dla wielu wątków (ReadAt).
type Reader struct {
	f      *os.File
	Header Header

	mu    sync.Mutex
	root  []entry
	leafs map[uint64][]entry // katalogi liści po offsecie · ograniczone do maxLeafs
	order []uint64
}

const maxLeafs = 512 // ~ kilka MB pamięci - Polska ma rzędu kilkuset liści

// open - otwiera plik i wczytuje nagłówek oraz katalog główny.
func Open(path string) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	r := &Reader{f: f, leafs: map[uint64][]entry{}}
	if err := r.readHeader(); err != nil {
		f.Close()
		return nil, err
	}
	root, err := r.readDir(r.Header.RootOffset, r.Header.RootLength)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("katalog główny: %w", err)
	}
	r.root = root
	return r, nil
}

// close - zamyka plik.
func (r *Reader) Close() error { return r.f.Close() }

func (r *Reader) readHeader() error {
	b := make([]byte, headerLen)
	if _, err := r.f.ReadAt(b, 0); err != nil {
		return fmt.Errorf("nagłówek: %w", err)
	}
	if string(b[0:7]) != "PMTiles" || b[7] != 3 {
		return errors.New("to nie jest PMTiles v3")
	}
	le := binary.LittleEndian
	e7 := func(o int) float64 { return float64(int32(le.Uint32(b[o:]))) / 1e7 }
	r.Header = Header{
		RootOffset: le.Uint64(b[8:]), RootLength: le.Uint64(b[16:]),
		LeafOffset: le.Uint64(b[40:]), LeafLength: le.Uint64(b[48:]),
		DataOffset: le.Uint64(b[56:]), DataLength: le.Uint64(b[64:]),
		InternalCompression: b[97], TileCompression: b[98], TileType: b[99],
		MinZoom: b[100], MaxZoom: b[101],
		MinLon: e7(102), MinLat: e7(106), MaxLon: e7(110), MaxLat: e7(114),
	}
	return nil
}

func (r *Reader) readDir(off, length uint64) ([]entry, error) {
	if length > 64<<20 {
		return nil, errors.New("za duży katalog")
	}
	b := make([]byte, length)
	if _, err := r.f.ReadAt(b, int64(off)); err != nil {
		return nil, err
	}
	switch r.Header.InternalCompression {
	case CompressionNone, CompressionUnknown:
	case CompressionGzip:
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		if b, err = io.ReadAll(zr); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("nieobsługiwana kompresja katalogów %d", r.Header.InternalCompression)
	}
	return parseDir(b)
}

func parseDir(b []byte) ([]entry, error) {
	rd := bytes.NewReader(b)
	next := func() (uint64, error) { return binary.ReadUvarint(rd) }
	n, err := next()
	if err != nil || n > 1<<24 {
		return nil, errors.New("zły katalog")
	}
	es := make([]entry, n)
	var id uint64
	for i := range es {
		d, err := next()
		if err != nil {
			return nil, err
		}
		id += d
		es[i].id = id
	}
	for i := range es {
		v, err := next()
		if err != nil {
			return nil, err
		}
		es[i].run = uint32(v)
	}
	for i := range es {
		v, err := next()
		if err != nil {
			return nil, err
		}
		es[i].length = uint32(v)
	}
	for i := range es {
		v, err := next()
		if err != nil {
			return nil, err
		}
		if v == 0 && i > 0 {
			es[i].offset = es[i-1].offset + uint64(es[i-1].length)
		} else {
			es[i].offset = v - 1
		}
	}
	return es, nil
}

// find - wpis z największym id ≤ szukanego (albo nil).
func find(es []entry, id uint64) *entry {
	i := sort.Search(len(es), func(i int) bool { return es[i].id > id }) - 1
	if i < 0 {
		return nil
	}
	return &es[i]
}

func (r *Reader) leaf(off, length uint64) ([]entry, error) {
	r.mu.Lock()
	es, ok := r.leafs[off]
	r.mu.Unlock()
	if ok {
		return es, nil
	}
	es, err := r.readDir(r.Header.LeafOffset+off, length)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if len(r.order) >= maxLeafs {
		delete(r.leafs, r.order[0])
		r.order = r.order[1:]
	}
	r.leafs[off] = es
	r.order = append(r.order, off)
	r.mu.Unlock()
	return es, nil
}

// tile - surowe bajty kafelka (skompresowane jak w pliku, patrz Header.TileCompression); nil gdy brak kafelka.
func (r *Reader) Tile(z uint8, x, y uint32) ([]byte, error) {
	if z < r.Header.MinZoom || z > r.Header.MaxZoom || z > 31 || x >= 1<<z || y >= 1<<z {
		return nil, nil
	}
	id := ZxyToID(z, x, y)
	dir := r.root
	for depth := 0; depth < 4; depth++ {
		e := find(dir, id)
		if e == nil {
			return nil, nil
		}
		if e.run > 0 {
			if id >= e.id+uint64(e.run) {
				return nil, nil
			}
			if e.length > 16<<20 {
				return nil, errors.New("za duży kafelek")
			}
			b := make([]byte, e.length)
			if _, err := r.f.ReadAt(b, int64(r.Header.DataOffset+e.offset)); err != nil {
				return nil, err
			}
			return b, nil
		}
		next, err := r.leaf(e.offset, uint64(e.length))
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return nil, errors.New("za głęboki katalog")
}

// ZxyToID - numer kafelka w PMTiles: wszystkie kafelki niższych poziomów + pozycja na krzywej Hilberta.
func ZxyToID(z uint8, x, y uint32) uint64 {
	if z == 0 {
		return 0
	}
	acc := (uint64(1)<<(2*uint64(z)) - 1) / 3
	for s := uint32(1) << (z - 1); s > 0; s >>= 1 {
		var rx, ry uint32
		if x&s != 0 {
			rx = 1
		}
		if y&s != 0 {
			ry = 1
		}
		acc += uint64(s) * uint64(s) * uint64((3*rx)^ry)
		// obrót ćwiartki
		if ry == 0 {
			if rx == 1 {
				x = s - 1 - x
				y = s - 1 - y
			}
			x, y = y, x
		}
	}
	return acc
}
