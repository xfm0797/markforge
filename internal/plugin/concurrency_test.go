package plugin

import (
	"sync"
	"testing"

	"github.com/markforge/markforge/internal/config"
)

// TestRegistryConcurrentAccess 回归测试：配置热重载与构建并发时不得出现竞态。
// GUI 保存配置会调用 SetConfig，而构建 goroutine 同时在读 Enabled/Options。
func TestRegistryConcurrentAccess(t *testing.T) {
	r := NewRegistry(nil)
	cfgOff := config.Default()
	cfgOn := config.Default()
	cfgOn.Plugins = []config.PluginConfig{{Name: "toc", Enabled: boolPtr(false)}}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if i%2 == 0 {
					r.SetConfig(cfgOn)
				} else {
					r.SetConfig(cfgOff)
				}
			}
		}(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_, _ = r.Enabled("toc")
				_ = r.Options("toc")
				_ = r.List()
			}
		}()
	}
	wg.Wait()
}

func boolPtr(b bool) *bool { return &b }
