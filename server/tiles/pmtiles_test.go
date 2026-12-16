package tiles

import (
	"bytes"
	"compress/gzip"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"testing"
)

func TestZxyToID(t *testing.T) {
	cases := []struct {
		z    uint8
		x, y uint32
		id   uint64
	}{
		{0, 0, 0, 0},
		{1, 0, 0, 1}, {1, 0, 1, 2}, {1, 1, 1, 3}, {1, 1, 0, 4},
		{2, 0, 0, 5},
		{3, 7, 0, 84}, // ostatni kafelek z3 = 21+63 = 84 (krzywa Hilberta kończy się w prawym górnym rogu)
	}
	for _, c := range cases {
		if got := ZxyToID(c.z, c.x, c.y); got != c.id {
			t.Errorf("ZxyToID(%d,%d,%d) = %d, chcę %d", c.z, c.x, c.y, got, c.id)
		}
	}
	// różne kafelki na tym samym poziomie → różne numery
	seen := map[uint64]bool{}
	for x := uint32(0); x < 16; x++ {
		for y := uint32(0); y < 16; y++ {
			id := ZxyToID(4, x, y)
			if seen[id] || id < 85 || id >= 85+256 {
				t.Fatalf("zły numer %d dla 4/%d/%d", id, x, y)
			}
			seen[id] = true
		}
	}
}

// TestAgainstCLI - porównanie z programem pmtiles na prawdziwym wycinku (PMTILES_TEST_FILE + PMTILES_BIN).
func TestAgainstCLI(t *testing.T) {
	file, bin := os.Getenv("PMTILES_TEST_FILE"), os.Getenv("PMTILES_BIN")
	if file == "" || bin == "" {
		t.Skip("brak PMTILES_TEST_FILE / PMTILES_BIN")
	}
	r, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	t.Logf("nagłówek: %+v", r.Header)
	checked := 0
	// centrum wycinka na kolejnych poziomach
	for z := r.Header.MinZoom; z <= r.Header.MaxZoom; z++ {
		n := float64(uint32(1) << z)
		cx := uint32((18.64 + 180) / 360 * n)
		cy := latToY(54.35, z)
		for dx := uint32(0); dx < 2; dx++ {
			x, y := cx+dx, cy
			if x >= 1<<z {
				continue
			}
			got, err := r.Tile(z, x, y)
			if err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(bin, "tile", file, strconv.Itoa(int(z)), strconv.Itoa(int(x)), strconv.Itoa(int(y))).Output()
			if err != nil {
				t.Fatalf("pmtiles tile %d/%d/%d: %v", z, x, y, err)
			}
			if !bytes.Equal(gunzipMaybe(t, got), gunzipMaybe(t, out)) {
				t.Errorf("kafelek %d/%d/%d różny: %d vs %d B", z, x, y, len(got), len(out))
			}
			checked++
		}
	}
	if missing, _ := r.Tile(10, 0, 0); missing != nil {
		t.Error("kafelek poza wycinkiem powinien być pusty")
	}
	t.Logf("sprawdzone kafelki: %d", checked)
}

func latToY(lat float64, z uint8) uint32 {
	r := lat * math.Pi / 180
	return uint32((1 - math.Log(math.Tan(r)+1/math.Cos(r))/math.Pi) / 2 * float64(uint32(1)<<z))
}

func gunzipMaybe(t *testing.T, b []byte) []byte {
	if len(b) < 2 || b[0] != 0x1f || b[1] != 0x8b {
		return b
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
