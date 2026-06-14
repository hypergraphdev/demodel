// Package sysinfo 用 best-effort 的方式探测本机硬件画像,
// 让去中心化网络"看得见"每个节点的算力档次,并在路由平局时辅助择优。
// 探测全部失败也不影响运行——画像为空、权重取保守值,路由退化为按空闲度选择。
package sysinfo

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Info 是本机硬件画像。
type Info struct {
	Label string // 人类可读,如 "Apple M3 Pro · 48GB" / "NVIDIA GeForce RTX 4090 · 24GB VRAM"
	Power int    // 粗略性能权重 0-100,仅在路由"空闲度相同"时用来优先选更强的机器
}

// Detect 探测本机硬件,never panics。
func Detect() Info {
	ramGB := ramGB()

	// 优先识别独立 NVIDIA GPU(4090 这类工作站)。
	if name, vramGB, ok := nvidiaGPU(); ok {
		label := name
		if vramGB > 0 {
			label = fmt.Sprintf("%s · %dGB VRAM", name, vramGB)
		}
		return Info{Label: label, Power: clamp(70+vramGB, 0, 100)}
	}

	cpu := cpuName()
	// Apple Silicon:统一内存,GPU 与内存共享,内存越大能扛越大的模型。
	if runtime.GOOS == "darwin" {
		return Info{Label: withRAM(cpu, ramGB), Power: clamp(30+ramGB/2, 0, 100)}
	}
	// 其余按纯 CPU 看待。
	return Info{Label: withRAM(cpu, ramGB) + " (CPU)", Power: clamp(10+ramGB/4, 0, 100)}
}

// withRAM 拼接 "设备 · NGB";内存未知时只返回设备名。
func withRAM(device string, ramGB int) string {
	if ramGB > 0 {
		return fmt.Sprintf("%s · %dGB", device, ramGB)
	}
	return device
}

// nvidiaGPU 通过 nvidia-smi 取首块 GPU 的名字与显存(GB);无 GPU 或无该命令则 ok=false。
func nvidiaGPU() (name string, vramGB int, ok bool) {
	out := run(2*time.Second, "nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits")
	line := firstLine(out)
	if line == "" {
		return "", 0, false
	}
	parts := strings.SplitN(line, ",", 2)
	name = strings.TrimSpace(parts[0])
	if len(parts) == 2 {
		if mb, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil {
			vramGB = mb / 1024
		}
	}
	return name, vramGB, name != ""
}

// cpuName 返回处理器型号(darwin 用 sysctl,linux 读 /proc/cpuinfo)。
func cpuName() string {
	switch runtime.GOOS {
	case "darwin":
		if n := firstLine(run(time.Second, "sysctl", "-n", "machdep.cpu.brand_string")); n != "" {
			return n
		}
	case "linux":
		if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
			for _, l := range strings.Split(string(data), "\n") {
				if k, v, found := strings.Cut(l, ":"); found && strings.TrimSpace(k) == "model name" {
					return strings.TrimSpace(v)
				}
			}
		}
	}
	return runtime.GOARCH + " CPU"
}

// ramGB 返回物理内存(GB),探测失败返回 0。
func ramGB() int {
	switch runtime.GOOS {
	case "darwin":
		if b, err := strconv.ParseInt(firstLine(run(time.Second, "sysctl", "-n", "hw.memsize")), 10, 64); err == nil {
			return int(b / (1 << 30))
		}
	case "linux":
		if data, err := os.ReadFile("/proc/meminfo"); err == nil {
			for _, l := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(l, "MemTotal:") {
					f := strings.Fields(l) // ["MemTotal:", "32768000", "kB"]
					if len(f) >= 2 {
						if kb, err := strconv.Atoi(f[1]); err == nil {
							return kb / (1 << 20)
						}
					}
				}
			}
		}
	}
	return 0
}

// run 带超时执行命令,只取标准输出;任何错误都返回空串(best-effort)。
func run(timeout time.Duration, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func firstLine(s string) string {
	return strings.TrimSpace(strings.SplitN(strings.TrimSpace(s), "\n", 2)[0])
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
