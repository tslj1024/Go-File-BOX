package main

import (
	"archive/zip"
	"embed"
	"flag"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
)

//go:embed ui/*
var uiFS embed.FS
var rootDir string
var titleStr string // 标题

type FileInfo struct {
	Name       string
	IsDir      bool
	Size       string
	SizeBytes  int64 // 真实字节数
	ModTime    string
	ModTimeRaw string // ISO8601 格式
	URL        string
}

// 面包屑导航
type Breadcrumb struct {
	Name   string
	URL    string
	IsRoot bool // true 表示是左侧的 📁 图标
}

func main() {
	// 参数解析
	port := flag.String("port", "8080", "Port to listen on")
	addr := flag.String("addr", "localhost", "Address to bind to (use 0.0.0.0 for LAN)")
	open := flag.Bool("open", false, "Open browser automatically")
	hide := flag.Bool("hide", false, "Show hidden file or directory")
	quiet := flag.Bool("quiet", false, "Disable request logging")
	title := flag.String("title", "Go-File-BOX", "Title of the web site")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [OPTIONS] [DIRECTORY]\n", os.Args[0])
		fmt.Println("\nOptions:")
		flag.PrintDefaults()
	}
	flag.Parse()

	bindAddr := fmt.Sprintf("%s:%s", *addr, *port)
	titleStr = *title

	// 设定根目录
	rootDir = "."
	if args := flag.Args(); len(args) > 0 {
		fmt.Println("Serving directory:", args)
		rootDir = args[0]
	}

	absDir, err := filepath.Abs(rootDir)
	if err != nil {
		log.Fatalf("Invalid directory: %v", err)
	}
	if _, err := os.Stat(absDir); os.IsNotExist(err) {
		log.Fatalf("Directory not found: %s", absDir)
	}

	// 创建主 handler
	mux := http.NewServeMux()
	// 添加下载处理
	mux.HandleFunc("/download", handleDownload)

	// 1. 提供内置 UI 资源（CSS/JS）
	uiHandler := http.FileServer(http.FS(getUIFS()))
	mux.Handle("/__gfb__/", http.StripPrefix("/__gfb__", uiHandler))

	// 2. 主请求处理
	fileServer := http.FileServer(http.Dir(absDir))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := filepath.Join(absDir, r.URL.Path)

		if info, err := os.Stat(path); err == nil && info.IsDir() {
			// 检查是否有用户自己的 index.html
			//if _, err := os.Stat(filepath.Join(path, "index.html")); os.IsNotExist(err) {
			// 渲染 Go-File-BOX 内置目录页
			serveCustomListing(w, r, path, hide)
			return
			//}
		}
		// 否则交给默认 file server
		fileServer.ServeHTTP(w, r)
	})

	// 3. 可选中间件
	var handler http.Handler = mux
	if !*quiet {
		// 如果指定 --quiet 参数，则关闭日志
		handler = loggingMiddleware(handler)
	}
	if *open {
		// 使用 --open 参数自动打开浏览器
		go openBrowser(fmt.Sprintf("http://%s", bindAddr))
	}

	// 4. 启动服务器
	server := &http.Server{Addr: bindAddr, Handler: handler}
	fmt.Printf("Serving %s on http://%s\n", absDir, bindAddr)
	fmt.Printf("Visit: http://%s\n", bindAddr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}

	// 5. 监听退出信号
	done := make(chan bool, 1)
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		<-c
		fmt.Println("\nShutting down gracefully...")
		server.Close()
		done <- true
	}()
	<-done
	fmt.Println("Server stopped.")
}

// 处理下载请求
func handleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	paths := r.FormValue("paths")
	if paths == "" {
		http.Error(w, "No paths selected", http.StatusBadRequest)
		return
	}
	pathList := strings.Split(paths, ",")
	// 清理并验证路径
	var cleanPaths [][]string
	var physicalPaths []string
	for _, p := range pathList {
		cp := filepath.Clean(p)
		if strings.Contains(cp, "..") || cp == "." {
			continue
		}
		cleanPaths = append(cleanPaths, strings.Split(cp, "/"))
		physicalPaths = append(physicalPaths, filepath.Join(rootDir, strings.TrimPrefix(p, "/")))
	}
	if len(physicalPaths) == 0 {
		http.Error(w, "No valid paths", http.StatusBadRequest)
		return
	}

	// 特殊情况：只选中 1 个普通文件 → 直接下载
	if len(physicalPaths) == 1 {
		info, err := os.Stat(physicalPaths[0])
		if err == nil && !info.IsDir() {
			// 设置正确的 Content-Disposition
			filename := filepath.Base(physicalPaths[0])
			w.Header().Set("Content-Disposition", `attachment; filename="`+url.PathEscape(filename)+`"`)
			http.ServeFile(w, r, physicalPaths[0])
			return
		}
	}
	// 其他情况：打包 ZIP（包括单个文件夹、多个文件等）
	// 计算公共前缀
	commonPrefix := longestCommonPrefix(cleanPaths)
	var zipBaseName string
	if len(commonPrefix) > 0 {
		zipBaseName = commonPrefix[len(commonPrefix)-1] // 用最后一个目录名作为 ZIP 名
	} else {
		zipBaseName = "download"
	}

	// 设置响应头
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+url.PathEscape(zipBaseName+".zip")+`"`)

	zw := zip.NewWriter(w)
	defer zw.Close()

	// 4. 添加每个路径到 ZIP
	for i, physPath := range physicalPaths {
		relInZip := ""
		if len(commonPrefix) > 0 {
			// 构造 ZIP 内路径：去掉公共前缀
			relParts := cleanPaths[i][len(commonPrefix):]
			relInZip = strings.Join(relParts, "/")
		} else {
			relInZip = strings.Join(cleanPaths[i], "/")
		}

		info, err := os.Stat(physPath)
		if err != nil {
			continue // 或返回错误
		}
		if info.IsDir() {
			err = addDirToZipWithPrefix(zw, physPath, relInZip)
		} else {
			err = addFileToZip(zw, physPath, relInZip)
		}
		if err != nil {
			log.Printf("Failed to add %s to zip: %v", physPath, err)
			// 可选择继续或中断
		}
	}
}

// longestCommonPrefix 返回多个路径 slice 的公共前缀
func longestCommonPrefix(paths [][]string) []string {
	if len(paths) == 0 {
		return nil
	}
	common := paths[0]
	for _, p := range paths[1:] {
		minLen := len(common)
		if len(p) < minLen {
			minLen = len(p)
		}
		i := 0
		for i < minLen && common[i] == p[i] {
			i++
		}
		common = common[:i]
		if len(common) == 0 {
			break
		}
	}
	return common
}

// addDirToZipWithPrefix 递归添加目录，使用指定的 ZIP 前缀
func addDirToZipWithPrefix(zipW *zip.Writer, dirPath, zipPrefix string) error {
	return filepath.Walk(dirPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil // 目录会在文件时自动创建
		}
		// 计算相对于 dirPath 的路径
		rel, err := filepath.Rel(dirPath, path)
		if err != nil {
			return err
		}
		zipPath := filepath.ToSlash(filepath.Join(zipPrefix, rel))
		return addFileToZip(zipW, path, zipPath)
	})
}

// addFileToZip 添加单个文件到 ZIP
func addFileToZip(zipW *zip.Writer, filePath, zipPath string) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return err
	}

	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = filepath.ToSlash(zipPath)
	header.Method = zip.Deflate

	writer, err := zipW.CreateHeader(header)
	if err != nil {
		return err
	}

	_, err = io.Copy(writer, file)
	return err
}

// getUIFS 返回以 "ui/" 为根的文件系统
func getUIFS() fs.FS {
	fsys, err := fs.Sub(uiFS, "ui")
	if err != nil {
		panic("failed to create sub-FS for ui")
	}
	return fsys
}

// 渲染自定义目录页
func serveCustomListing(w http.ResponseWriter, r *http.Request, dirPath string, hideDir *bool) {
	files, err := os.ReadDir(dirPath)
	if err != nil {
		http.Error(w, "Unable to read directory", http.StatusInternalServerError)
		return
	}

	var items []FileInfo
	baseURL := r.URL.Path
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}

	for _, f := range files {
		info, _ := f.Info()
		if info == nil {
			continue
		}
		name := f.Name()

		// 指定 --hide 显示隐藏文件
		if !*hideDir && strings.HasPrefix(name, ".") {
			continue
		}

		isDir := f.IsDir()
		sizeStr := "-"
		var sizeBytes int64 = 0

		if !isDir {
			sizeBytes = info.Size()
			sizeStr = formatFileSize(sizeBytes)
		}

		modTime := info.ModTime()
		modTimeDisplay := modTime.Format("2006-01-02 15:04")
		modTimeRaw := modTime.UTC().Format(time.RFC3339) // ISO8601

		encodedName := url.QueryEscape(name)
		urlPath := baseURL + encodedName
		if isDir {
			urlPath += "/"
		}

		items = append(items, FileInfo{
			Name:       name,
			IsDir:      isDir,
			Size:       sizeStr,
			SizeBytes:  sizeBytes,
			ModTime:    modTimeDisplay,
			ModTimeRaw: modTimeRaw,
			URL:        urlPath,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return items[i].Name < items[j].Name
	})

	tmplBytes, err := uiFS.ReadFile("ui/index.html")
	if err != nil {
		http.Error(w, "UI template missing", http.StatusInternalServerError)
		return
	}

	tmpl, err := template.New("listing").Parse(string(tmplBytes))
	if err != nil {
		http.Error(w, "Template parse error", http.StatusInternalServerError)
		return
	}

	var breadcrumbs []Breadcrumb
	cleanPath := strings.Trim(r.URL.Path, "/")
	pathParts := strings.Split(cleanPath, "/")

	// 始终添加根目录 📁（固定）
	breadcrumbs = append(breadcrumbs, Breadcrumb{
		Name:   "📁 HOME",
		URL:    "/",
		IsRoot: true,
	})

	// 如果当前不是根目录，添加各级路径
	if cleanPath != "" {
		currentSegments := []string{}
		for _, part := range pathParts {
			if part == "" {
				continue
			}
			currentSegments = append(currentSegments, part)
			// 构建该级 URL
			encodedSegs := make([]string, len(currentSegments))
			for i, seg := range currentSegments {
				encodedSegs[i] = url.QueryEscape(seg)
			}
			urlPath := "/" + strings.Join(encodedSegs, "/") + "/"
			breadcrumbs = append(breadcrumbs, Breadcrumb{
				Name:   part,
				URL:    urlPath,
				IsRoot: false,
			})
		}
	}

	// === 更新 data 结构体 ===
	data := struct {
		Title       string
		Path        string
		Items       []FileInfo
		Breadcrumbs []Breadcrumb
	}{
		Title:       titleStr,
		Path:        r.URL.Path,
		Items:       items,
		Breadcrumbs: breadcrumbs,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	tmpl.Execute(w, data)
}

// 格式化文件大小
func formatFileSize(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

// 请求日志中间件

type loggingResponseWriter struct {
	http.ResponseWriter
	statusCode int
	size       int
}

func (lrw *loggingResponseWriter) WriteHeader(code int) {
	lrw.statusCode = code
	lrw.ResponseWriter.WriteHeader(code)
}

func (lrw *loggingResponseWriter) Write(data []byte) (int, error) {
	n, err := lrw.ResponseWriter.Write(data)
	lrw.size += n
	return n, err
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lw := &loggingResponseWriter{ResponseWriter: w, statusCode: 200}
		next.ServeHTTP(lw, r)
		log.Printf("%s %s %d %d bytes", r.Method, r.URL.Path, lw.statusCode, lw.size)
	})
}

// 打开浏览器
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("Failed to open browser: %v", err)
	}
}
