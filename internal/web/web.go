// Package web 内嵌 Next.js 静态导出产物（照 easm 惯例：scripts/build-spa.sh 注入 spa/build）。
// 未构建时内嵌占位页，Go 编译不阻断。
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:spa/build
var spaFS embed.FS

// Handler 服务 /next/ 前缀下的静态 SPA（basePath=/next，trailingSlash）。
func Handler() http.Handler {
	sub, err := fs.Sub(spaFS, "spa/build")
	if err != nil {
		panic(err)
	}
	file := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/next")
		if p == "" {
			p = "/"
		}
		// 目录请求由 FileServer 直服 index.html；不改写为 /index.html（会触发 301 循环）
		r2 := new(http.Request)
		*r2 = *r
		r2.URL.Path = p
		file.ServeHTTP(w, r2)
	})
}