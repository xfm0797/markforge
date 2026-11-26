package config

import "runtime"

// numCPU 提取为变量，便于测试中替换。
var numCPU = runtime.NumCPU
