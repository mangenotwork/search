package segment

import (
	"bytes"
	"math"
	"testing"
)

func TestUvarintsRoundTrip(t *testing.T) {
	vals := []uint64{0, 1, 2, 127, 128, 300, 1 << 32, math.MaxUint64}
	data := EncodeUvarints(vals)
	got, err := DecodeUvarints(data)
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if len(got) != len(vals) {
		t.Fatalf("数量不符: %d != %d", len(got), len(vals))
	}
	for i := range vals {
		if got[i] != vals[i] {
			t.Fatalf("第 %d 个值不符: %d != %d", i, got[i], vals[i])
		}
	}
}

func TestDecodeUvarintsTruncated(t *testing.T) {
	if _, err := DecodeUvarints([]byte{0x80}); err == nil {
		t.Fatal("截断的 varint 应报错")
	}
}

func TestDeltasRoundTrip(t *testing.T) {
	ids := []uint32{0, 1, 2, 127, 128, 100000}
	data, err := EncodeDeltas(ids)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeDeltas(data)
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	for i := range ids {
		if got[i] != ids[i] {
			t.Fatalf("第 %d 个 docId 不符: %d != %d", i, got[i], ids[i])
		}
	}
}

func TestEncodeDeltasRejectsNonIncreasing(t *testing.T) {
	if _, err := EncodeDeltas([]uint32{5, 5}); err == nil {
		t.Fatal("非递增序列应报错")
	}
	if _, err := EncodeDeltas([]uint32{5, 4}); err == nil {
		t.Fatal("递减序列应报错")
	}
}

func TestDecodeDeltasRejectsZeroDelta(t *testing.T) {
	if _, err := DecodeDeltas([]byte{0x00, 0x00}); err == nil {
		t.Fatal("零增量应报错")
	}
}

func FuzzDecodeUvarints(f *testing.F) {
	f.Add([]byte{0})
	f.Add([]byte{0xff, 0x01})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = DecodeUvarints(b)
	})
}

func FuzzDecodeDeltas(f *testing.F) {
	f.Add([]byte{1, 2, 3})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = DecodeDeltas(b)
	})
}

func TestTermBlockRoundTrip(t *testing.T) {
	terms := [][]byte{
		[]byte("a"), []byte("ab"), []byte("abc"), []byte("b"),
		[]byte("福"), []byte("福彩"), []byte("福彩双色球"),
	}
	data, err := EncodeTermBlock(terms)
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	got, err := DecodeTermBlock(data)
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if len(got) != len(terms) {
		t.Fatalf("数量不符: %d != %d", len(got), len(terms))
	}
	for i := range terms {
		if !bytes.Equal(got[i], terms[i]) {
			t.Fatalf("第 %d 个 term 不符: %q != %q", i, got[i], terms[i])
		}
	}
}

func TestTermBlockEmpty(t *testing.T) {
	data, err := EncodeTermBlock(nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeTermBlock(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("空块应为 0 个 term，实际 %d", len(got))
	}
}

func TestTermBlockRejectsUnsorted(t *testing.T) {
	if _, err := EncodeTermBlock([][]byte{[]byte("b"), []byte("a")}); err == nil {
		t.Fatal("乱序 term 应报错")
	}
}

func TestDecodeTermBlockTruncated(t *testing.T) {
	data, err := EncodeTermBlock([][]byte{[]byte("abc"), []byte("abd")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeTermBlock(data[:len(data)-1]); err == nil {
		t.Fatal("截断的 term 块应报错")
	}
}

func FuzzDecodeTermBlock(f *testing.F) {
	f.Add([]byte{0})
	f.Add([]byte{2, 0, 1, 'a', 0, 2, 'b', 'c'})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = DecodeTermBlock(b)
	})
}
