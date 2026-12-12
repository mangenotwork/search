package segment

import (
	"math"
	"testing"
)

func TestPackBitsRoundTrip(t *testing.T) {
	for width := uint8(1); width <= 32; width++ {
		maxv := uint32(1)
		if width == 32 {
			maxv = math.MaxUint32
		} else {
			maxv = (1 << width) - 1
		}
		values := []uint32{0, 1, maxv, maxv / 2, maxv / 3}
		if width == 1 {
			values = []uint32{0, 1, 1, 0, 1}
		}
		data := PackBits(values, width)
		got, err := UnpackBits(data, len(values), width)
		if err != nil {
			t.Fatalf("width=%d 解包失败: %v", width, err)
		}
		for i := range values {
			if got[i] != values[i] {
				t.Fatalf("width=%d 第 %d 个值不符: %d != %d", width, i, got[i], values[i])
			}
		}
	}
}

func TestPackBitsEmpty(t *testing.T) {
	data := PackBits(nil, 3)
	if len(data) != 0 {
		t.Fatalf("空输入应产生空数据: %d", len(data))
	}
	got, err := UnpackBits(nil, 0, 3)
	if err != nil || len(got) != 0 {
		t.Fatalf("空解包失败: %v", err)
	}
}

func TestUnpackBitsErrors(t *testing.T) {
	if _, err := UnpackBits([]byte{0}, 10, 8); err == nil {
		t.Fatal("数据不足应报错")
	}
	if _, err := UnpackBits(nil, 1, 33); err == nil {
		t.Fatal("位宽过大应报错")
	}
	if _, err := UnpackBits(nil, -1, 1); err == nil {
		t.Fatal("负数数量应报错")
	}
}

func TestBitWidth(t *testing.T) {
	cases := map[uint32]uint8{
		0:              1,
		1:              1,
		2:              2,
		3:              2,
		4:              3,
		255:            8,
		256:            9,
		math.MaxUint32: 32,
	}
	for v, want := range cases {
		if got := bitWidth(v); got != want {
			t.Fatalf("bitWidth(%d)=%d，期望 %d", v, got, want)
		}
	}
}

func FuzzUnpackBits(f *testing.F) {
	f.Add([]byte{0x01}, uint8(1), 8)
	f.Add([]byte{0xff, 0xff}, uint8(16), 16)
	f.Fuzz(func(t *testing.T, data []byte, width uint8, n int) {
		if n < 0 || n > 1024 {
			return
		}
		if width == 0 || width > 32 {
			return
		}
		_, _ = UnpackBits(data, n, width)
	})
}
