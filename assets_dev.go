//go:build devassets

package main

import (
	"context"
	"fmt"
	"hash/fnv"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// devAssets 是 devassets 构建的静态资源目录，相对于启动时的工作目录。
const devAssets = "frontend/dist"

// assetServerOptions 直接从磁盘读取前端产物，前端重新构建后无需重新编译 Go。
func assetServerOptions() (*assetserver.Options, error) {
	if _, err := os.Stat(filepath.Join(devAssets, "index.html")); err != nil {
		return nil, fmt.Errorf("资源目录 %s 缺少 index.html，请先在 frontend 目录运行 bun run build: %w", devAssets, err)
	}
	noStore := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
		})
	}
	return &assetserver.Options{Assets: os.DirFS(devAssets), Middleware: noStore}, nil
}

// devWatch 轮询资源目录，构建产物变化后刷新界面。Go 进程和任务状态保持不变。
func devWatch(ctx context.Context) {
	go func() {
		last := assetsStamp()
		ticker := time.NewTicker(300 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			current := assetsStamp()
			if current == last {
				continue
			}
			time.Sleep(100 * time.Millisecond) // 等构建把文件写完
			last = assetsStamp()
			fmt.Fprintln(os.Stderr, "dev: 前端产物已更新，刷新界面")
			runtime.WindowReload(ctx)
		}
	}()
}

// assetsStamp 用文件路径、修改时间和大小概括资源目录的当前状态。
func assetsStamp() string {
	h := fnv.New64a()
	_ = filepath.WalkDir(devAssets, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		h.Write([]byte(path))
		h.Write([]byte(info.ModTime().String()))
		h.Write([]byte(strconv.FormatInt(info.Size(), 10)))
		return nil
	})
	return strconv.FormatUint(h.Sum64(), 16)
}
