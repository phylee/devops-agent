//go:build !devassets

package main

import (
	"context"
	"embed"
	"io/fs"

	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

// 正式构建把前端产物嵌进二进制，导出的 .app 单文件即可运行。
//
//go:embed all:frontend/dist
var frontend embed.FS

func assetServerOptions() (*assetserver.Options, error) {
	assets, err := fs.Sub(frontend, "frontend/dist")
	if err != nil {
		return nil, err
	}
	return &assetserver.Options{Assets: assets}, nil
}

// devWatch 只在 devassets 构建里做热刷新。
func devWatch(context.Context) {}
