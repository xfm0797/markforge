package deploy

import (
	"context"
	"sync"
	"sync/atomic"
)

// defaultUploadWorkers 是单次部署的并发上传数。
//
// Netlify / Vercel 对单站点的并发上传比较敏感（5 个以上容易撞 429），
// 4 是吞吐与限流之间比较稳的取值；GitHub 的 blob 接口可以到 8。
const defaultUploadWorkers = 4

// each 并发执行 fn(0..n-1)，最多 workers 个任务同时进行。
//
// 任一任务失败立即取消其余任务并返回第一个错误——部署是个整体，
// 少传一个文件的结果就是站点 404，没必要把剩下的几百个文件传完。
func each(ctx context.Context, n, workers int, fn func(ctx context.Context, i int) error) error {
	if n <= 0 {
		return nil
	}
	if workers <= 0 {
		workers = defaultUploadWorkers
	}
	if workers > n {
		workers = n
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
	)
	jobs := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if err := fn(ctx, i); err != nil {
					once.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
			}
		}()
	}

feed:
	for i := 0; i < n; i++ {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// progress 定期汇报上传进度，避免每个文件打一行刷屏。
type progress struct {
	total int64
	step  int64
	done  atomic.Int64
	log   *logger
}

func newProgress(total int, log *logger) *progress {
	step := int64(total) / 10
	if step < 1 {
		step = 1
	}
	return &progress{total: int64(total), step: step, log: log}
}

// add 累加已完成数量，每完成 10% 记一条日志。
func (p *progress) add() {
	if p == nil {
		return
	}
	n := p.done.Add(1)
	if n%p.step == 0 || n == p.total {
		p.log.infof("上传进度 %d/%d（%d%%）", n, p.total, n*100/p.total)
	}
}
