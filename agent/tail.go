// tail 增量读取：inode+offset 断点、轮转/截断检测、半行缓存（只发完整行）。
package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"syscall"
	"time"
)

// Record 一条上报记录（offset=行起始字节偏移，供平台幂等水位）。
type Record struct {
	Source string `json:"source"`
	Layer  string `json:"layer"`
	File   string `json:"file"`
	Inode  uint64 `json:"inode"`
	Offset int64  `json:"offset"`
	Raw    string `json:"raw"`
}

type fileState struct {
	Inode  uint64 `json:"inode"`
	Offset int64  `json:"offset"`
}

type tailer struct {
	path   string
	src    Source
	f      *os.File
	inode  uint64
	offset int64
	st     fileState
}

func inodeOf(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino)
	}
	return 0
}

// open 按断点续开；inode 变化=轮转（新文件从头读）、size<offset=截断 → 从头读。
func (t *tailer) open(fromBeginning bool) error {
	fi, err := os.Stat(t.path)
	if err != nil {
		return err
	}
	inode := inodeOf(fi)
	rotated := false
	if t.f != nil {
		if inode != t.inode || fi.Size() < t.offset {
			rotated = inode != t.inode
			t.f.Close()
			t.f = nil
			t.offset = 0
		}
	}
	if t.f == nil {
		f, err := os.Open(t.path)
		if err != nil {
			return err
		}
		t.f, t.inode = f, inode
		switch {
		case t.st.Inode == inode && t.st.Offset > 0:
			t.offset = t.st.Offset // 重启续采
		case rotated:
			t.offset = 0 // 轮转后的新文件从头读
		case !fromBeginning:
			t.offset = fi.Size() // 首次发现只追新增
		}
		if _, err := t.f.Seek(t.offset, io.SeekStart); err != nil {
			return err
		}
	}
	return nil
}

// readLines 读出新增完整行；offset 推进到最后一完整行末尾。
func (t *tailer) readLines() ([]Record, error) {
	if t.f == nil {
		return nil, nil
	}
	br := bufio.NewReader(t.f)
	var out []Record
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			off := t.offset
			t.offset += int64(len(line))
			out = append(out, Record{
				Source: t.src.Name, Layer: t.src.Layer, File: t.path,
				Inode: t.inode, Offset: off, Raw: string(line),
			})
		} else {
			// 半行不推进 offset：seek 回退，下次轮询重读续接
			if _, serr := t.f.Seek(t.offset, io.SeekStart); serr != nil {
				return out, serr
			}
			break
		}
		if err != nil {
			break
		}
	}
	return out, nil
}

func (t *tailer) pos() fileState { return fileState{Inode: t.inode, Offset: t.offset} }

// state 持久化（tmp+rename 原子写，照 lts-portal 惯例）。
type stateFile struct {
	Files map[string]fileState `json:"files"`
}

func loadState(path string) stateFile {
	st := stateFile{Files: map[string]fileState{}}
	b, err := os.ReadFile(path)
	if err == nil {
		json.Unmarshal(b, &st)
	}
	if st.Files == nil {
		st.Files = map[string]fileState{}
	}
	return st
}

func saveState(path string, st stateFile) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func lagSec(fi os.FileInfo) float64 { return time.Since(fi.ModTime()).Seconds() }