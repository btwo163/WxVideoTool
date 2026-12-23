package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
)

const decryptPrefixLen = 131072 // 128 KB

type Isaac64 struct {
	randrsl [256]uint64
	randcnt uint64
	mm      [256]uint64
	aa      uint64
	bb      uint64
	cc      uint64
}

func NewIsaac64(seed uint64) *Isaac64 {
	i := &Isaac64{}
	i.randrsl[0] = seed
	i.randinit(true)
	return i
}

func (i *Isaac64) mix(a, b, c, d, e, f, g, h uint64) (uint64, uint64, uint64, uint64, uint64, uint64, uint64, uint64) {
	a -= e
	f ^= h >> 9
	h += a
	b -= f
	g ^= a << 9
	a += b
	c -= g
	h ^= b >> 23
	b += c
	d -= h
	a ^= c << 15
	c += d
	e -= a
	b ^= d >> 14
	d += e
	f -= b
	c ^= e << 20
	e += f
	g -= c
	d ^= f >> 17
	f += g
	h -= d
	e ^= g << 14
	g += h
	return a, b, c, d, e, f, g, h
}

func (i *Isaac64) randinit(flag bool) {
	var a, b, c, d, e, f, g, h uint64 = 0x9e3779b97f4a7c13, 0x9e3779b97f4a7c13,
		0x9e3779b97f4a7c13, 0x9e3779b97f4a7c13, 0x9e3779b97f4a7c13,
		0x9e3779b97f4a7c13, 0x9e3779b97f4a7c13, 0x9e3779b97f4a7c13

	for j := 0; j < 4; j++ {
		a, b, c, d, e, f, g, h = i.mix(a, b, c, d, e, f, g, h)
	}
	for j := 0; j < 256; j += 8 {
		if flag {
			a += i.randrsl[j]
			b += i.randrsl[j+1]
			c += i.randrsl[j+2]
			d += i.randrsl[j+3]
			e += i.randrsl[j+4]
			f += i.randrsl[j+5]
			g += i.randrsl[j+6]
			h += i.randrsl[j+7]
		}
		a, b, c, d, e, f, g, h = i.mix(a, b, c, d, e, f, g, h)
		i.mm[j], i.mm[j+1], i.mm[j+2], i.mm[j+3] = a, b, c, d
		i.mm[j+4], i.mm[j+5], i.mm[j+6], i.mm[j+7] = e, f, g, h
	}
	if flag {
		for j := 0; j < 256; j += 8 {
			a += i.mm[j]
			b += i.mm[j+1]
			c += i.mm[j+2]
			d += i.mm[j+3]
			e += i.mm[j+4]
			f += i.mm[j+5]
			g += i.mm[j+6]
			h += i.mm[j+7]
			a, b, c, d, e, f, g, h = i.mix(a, b, c, d, e, f, g, h)
			i.mm[j], i.mm[j+1], i.mm[j+2], i.mm[j+3] = a, b, c, d
			i.mm[j+4], i.mm[j+5], i.mm[j+6], i.mm[j+7] = e, f, g, h
		}
	}
	i.isaac64()
	i.randcnt = 256
}

func (i *Isaac64) isaac64() {
	i.cc++
	i.bb += i.cc
	for j := 0; j < 256; j++ {
		x := i.mm[j]
		switch j % 4 {
		case 0:
			i.aa = ^(i.aa ^ (i.aa << 21))
		case 1:
			i.aa = i.aa ^ (i.aa >> 5)
		case 2:
			i.aa = i.aa ^ (i.aa << 12)
		case 3:
			i.aa = i.aa ^ (i.aa >> 33)
		}
		i.aa += i.mm[(j+128)%256]
		y := i.mm[(x>>3)%256] + i.aa + i.bb
		i.mm[j] = y
		i.bb = i.mm[(y>>11)%256] + x
		i.randrsl[j] = i.bb
	}
}

func (i *Isaac64) Generate(length int) []byte {
	result := make([]byte, length)
	pos := 0
	for pos < length {
		if i.randcnt == 0 {
			i.isaac64()
			i.randcnt = 256
		}
		i.randcnt--
		val := i.randrsl[i.randcnt]
		for k := 7; k >= 0 && pos < length; k-- {
			result[pos] = byte(val >> (8 * k))
			pos++
		}
	}
	return result
}

func LooksLikeMP4Header(header []byte) bool {
	if len(header) < 12 {
		return true
	}
	limit := len(header)
	if limit > 32 {
		limit = 32
	}
	for i := 4; i+4 <= limit; i++ {
		box := header[i : i+4]
		if bytes.Equal(box, []byte("ftyp")) ||
			bytes.Equal(box, []byte("styp")) ||
			bytes.Equal(box, []byte("moov")) ||
			bytes.Equal(box, []byte("mdat")) {
			return true
		}
	}
	return false
}

func DecryptFileTo(srcPath, dstPath string, seed uint64) error {
	if srcPath == dstPath {
		f, err := os.OpenFile(srcPath, os.O_RDWR, 0644)
		if err != nil {
			return fmt.Errorf("无法打开文件读写: %w", err)
		}
		defer f.Close()
		head := make([]byte, decryptPrefixLen)
		n, err := f.ReadAt(head, 0)
		if err != nil && err != io.EOF {
			return fmt.Errorf("读取文件头失败: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("文件为空")
		}
		head = head[:n]
		ks := NewIsaac64(seed).Generate(n)
		for idx := 0; idx < n; idx++ {
			head[idx] ^= ks[idx]
		}
		if !LooksLikeMP4Header(head) {
			return fmt.Errorf("解密后文件头不是有效 MP4/fMP4 格式，请核对 decode_key 是否正确（未修改原文件）")
		}
		if _, err := f.WriteAt(head, 0); err != nil {
			return fmt.Errorf("写回解密数据失败: %w", err)
		}
		return nil
	}

	fin, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("无法打开源文件: %w", err)
	}
	defer fin.Close()

	head := make([]byte, decryptPrefixLen)
	n, err := io.ReadFull(fin, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return fmt.Errorf("读取文件头失败: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("源文件为空")
	}
	head = head[:n]
	ks := NewIsaac64(seed).Generate(n)
	for idx := 0; idx < n; idx++ {
		head[idx] ^= ks[idx]
	}
	if !LooksLikeMP4Header(head) {
		return fmt.Errorf("解密后文件头不是有效 MP4/fMP4 格式，请核对 decode_key 是否正确")
	}

	fout, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return fmt.Errorf("无法创建输出文件: %w", err)
	}
	if _, err := fout.Write(head); err != nil {
		fout.Close()
		_ = os.Remove(dstPath)
		return fmt.Errorf("写入输出文件失败: %w", err)
	}
	if _, err := io.CopyBuffer(fout, fin, make([]byte, 256*1024)); err != nil {
		fout.Close()
		_ = os.Remove(dstPath)
		return fmt.Errorf("写入输出文件失败: %w", err)
	}
	return fout.Close()
}
