package segment

import "testing"

func roundTripPositions(t *testing.T, positions []Position) {
	t.Helper()
	data, err := encodePositions(positions)
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	off := 0
	got, err := decodePositions(data, &off, uint32(len(positions)))
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if off != len(data) {
		t.Fatalf("解码未消费全部数据: %d/%d", off, len(data))
	}
	if len(got) != len(positions) {
		t.Fatalf("数量不符: %d != %d", len(got), len(positions))
	}
	for i := range positions {
		if got[i] != positions[i] {
			t.Fatalf("第 %d 个位置不符: %+v != %+v", i, got[i], positions[i])
		}
	}
}

func TestPositionsSameValue(t *testing.T) {
	roundTripPositions(t, []Position{{0, 0, 0}, {0, 4, 8}, {0, 9, 20}})
}

func TestPositionsValueSwitch(t *testing.T) {
	roundTripPositions(t, []Position{{0, 0, 0}, {1, 100, 0}, {1, 105, 8}, {2, 220, 30}})
}

func TestPositionsJumpValue(t *testing.T) {
	// 值之间可能隔了没有命中的值，valueDelta 可以 >1。
	roundTripPositions(t, []Position{{0, 0, 5}, {3, 300, 0}})
}

func TestPositionsEmpty(t *testing.T) {
	roundTripPositions(t, nil)
}

func TestPositionsRejectsBadOrder(t *testing.T) {
	if _, err := encodePositions([]Position{{0, 5, 0}, {0, 3, 0}}); err == nil {
		t.Fatal("ordinal 回退应报错")
	}
	if _, err := encodePositions([]Position{{0, 1, 10}, {0, 2, 5}}); err == nil {
		t.Fatal("同值内起始偏移回退应报错")
	}
	if _, err := encodePositions([]Position{{2, 1, 0}, {1, 2, 0}}); err == nil {
		t.Fatal("valueIdx 回退应报错")
	}
}

func TestDecodePositionsTruncated(t *testing.T) {
	data, err := encodePositions([]Position{{0, 0, 0}, {0, 1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	off := 0
	if _, err := decodePositions(data[:len(data)-1], &off, 2); err == nil {
		t.Fatal("截断数据应报错")
	}
}
