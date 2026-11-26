package deploy

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestEachLimitsConcurrency(t *testing.T) {
	var cur, peak atomic.Int32
	const n, workers = 32, 4

	err := each(context.Background(), n, workers, func(ctx context.Context, i int) error {
		c := cur.Add(1)
		for {
			p := peak.Load()
			if c <= p || peak.CompareAndSwap(p, c) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		cur.Add(-1)
		return nil
	})
	if err != nil {
		t.Fatalf("不应出错: %v", err)
	}
	if peak.Load() > workers {
		t.Errorf("并发度超过上限：peak=%d, workers=%d", peak.Load(), workers)
	}
	if peak.Load() < 2 {
		t.Errorf("并发度异常低（%d），可能退化成串行", peak.Load())
	}
}

func TestEachStopsOnFirstError(t *testing.T) {
	var done atomic.Int32
	boom := errors.New("boom")
	err := each(context.Background(), 100, 2, func(ctx context.Context, i int) error {
		done.Add(1)
		if i == 3 {
			return boom
		}
		time.Sleep(time.Millisecond)
		return nil
	})
	if !errors.Is(err, boom) {
		t.Fatalf("应返回第一个错误，实际 %v", err)
	}
	// 取消后剩余任务不应全部执行；允许少量在途任务完成。
	if done.Load() >= 100 {
		t.Errorf("失败后仍在执行全部任务（%d）", done.Load())
	}
}

func TestEachEmpty(t *testing.T) {
	if err := each(context.Background(), 0, 4, func(context.Context, int) error {
		t.Fatal("空任务不应调用")
		return nil
	}); err != nil {
		t.Fatalf("空任务应返回 nil，实际 %v", err)
	}
}
