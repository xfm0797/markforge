package deploy

import (
	"context"
	"errors"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// errPollTimeout 表示轮询等待平台就绪超时。调用方通常只记一条警告，
// 因为部署其实还在平台上继续，用户稍后能在控制台看到结果。
var errPollTimeout = errors.New("等待平台就绪超时")

type retryPolicy struct {
	Attempts int           // 总尝试次数（含首次）
	Base     time.Duration // 首次退避时长
	Max      time.Duration // 单次退避上限
}

// defaultRetry 是部署请求的重试策略：4 次尝试，500ms 起指数退避。
//
// 部署是"点一下等结果"的长流程，一次偶发的 502 或 429 让整次部署作废、
// 用户从头再点一遍，体验代价远高于多等几秒。
var defaultRetry = retryPolicy{Attempts: 4, Base: 500 * time.Millisecond, Max: 8 * time.Second}

// doRequest 发送 HTTP 请求，对可重试的失败做指数退避。
//
// newReq 每次都必须返回全新请求：请求体已被读过的 http.Request 无法重放，
// 因此调用方要把 body 的构造放进闭包里（bytes.NewReader 每次新建）。
//
// 重试边界：
//   - 网络错误、408、425、429、5xx → 可重试；
//   - 429 表示请求被拒绝、服务端未处理，任何方法都安全；
//   - 其余 5xx 只对幂等方法重试，避免 POST 建部署在服务端已生效时重复创建。
func doRequest(ctx context.Context, client *http.Client, action string, newReq func() (*http.Request, error), log *logger) (*http.Response, []byte, error) {
	var (
		lastResp *http.Response
		lastBody []byte
		lastErr  error
	)
	for attempt := 0; attempt < defaultRetry.Attempts; attempt++ {
		if attempt > 0 {
			wait := backoff(defaultRetry, attempt, lastResp)
			if log != nil {
				log.warnf("%v；%s 后重试（%d/%d）", lastErr, wait.Round(time.Millisecond), attempt, defaultRetry.Attempts-1)
			}
			if err := sleepCtx(ctx, wait); err != nil {
				return lastResp, lastBody, err
			}
		}

		req, err := newReq()
		if err != nil {
			return nil, nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return nil, nil, cerr
			}
			lastErr = err
			continue // 传输层错误（连接重置、超时）几乎都值得重试
		}
		data, rerr := readBody(resp)
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if resp.StatusCode < 300 {
			return resp, data, nil
		}
		err = apiErr(resp, data, action)
		lastResp, lastBody, lastErr = resp, data, err
		if !retryableStatus(resp.StatusCode) {
			return resp, data, err
		}
		if resp.StatusCode >= 500 && !idempotent(req.Method) {
			return resp, data, err
		}
	}
	return lastResp, lastBody, lastErr
}

func retryableStatus(code int) bool {
	switch code {
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests,
		http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

func idempotent(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions:
		return true
	}
	return false
}

// backoff 计算第 attempt 次重试前的等待时间（attempt 从 1 开始）。
// 优先遵循服务端给的 Retry-After，其次指数退避 + ±20% 抖动，
// 抖动是为了避免并发上传同时退避、同时重试造成二次冲击。
func backoff(p retryPolicy, attempt int, resp *http.Response) time.Duration {
	if resp != nil {
		if d, ok := parseRetryAfter(resp.Header.Get("Retry-After")); ok {
			if d > p.Max {
				d = p.Max
			}
			return d
		}
	}
	d := p.Base << (attempt - 1)
	if d <= 0 || d > p.Max {
		d = p.Max
	}
	jitter := time.Duration(rand.Int63n(int64(d/5)+1)) - d/10
	return d + jitter
}

func parseRetryAfter(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0, true // 负数按"立即重试"处理
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
		return 0, true
	}
	return 0, false
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// poll 以固定间隔轮询，直到 done 返回 true、fn 返回错误、超时或 ctx 取消。
//
// 用 ticker 而不是 time.Sleep：用户点"取消"或关闭部署窗口时能立刻退出，
// 而不是傻等两秒再发一次没人要的请求。
//
// 首次检查立即执行——小站点上传完往往已经 ready，先等一个间隔纯属浪费。
func poll(ctx context.Context, interval, timeout time.Duration, fn func() (bool, error)) error {
	deadline := time.Now().Add(timeout)
	check := func() (bool, error) {
		done, err := fn()
		if err != nil {
			return false, err
		}
		if done {
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, errPollTimeout
		}
		return false, nil
	}
	if done, err := check(); err != nil || done {
		return err
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if done, err := check(); err != nil || done {
				return err
			}
		}
	}
}
