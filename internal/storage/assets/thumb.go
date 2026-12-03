package assets

import (
	"bytes"
	"container/list"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"os"
	"sync"

	_ "golang.org/x/image/webp"
)

// ThumbCache provides a bounded in-memory LRU cache for on-demand resized JPEG thumbnails.
// No persistent thumbs/ directory is written to disk.
type ThumbCache struct {
	mu       sync.Mutex
	maxBytes int64
	curBytes int64
	ll       *list.List
	items    map[string]*list.Element
}

type thumbEntry struct {
	key  string
	data []byte
}

func NewThumbCache(maxBytes int64) *ThumbCache {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024 * 1024
	}
	return &ThumbCache{
		maxBytes: maxBytes,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
	}
}

func (c *ThumbCache) Get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		return elem.Value.(*thumbEntry).data, true
	}
	return nil, false
}

func (c *ThumbCache) Put(key string, data []byte) {
	size := int64(len(data))
	if size > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		old := elem.Value.(*thumbEntry)
		c.curBytes -= int64(len(old.data))
		old.data = data
		c.curBytes += size
		c.ll.MoveToFront(elem)
	} else {
		elem := c.ll.PushFront(&thumbEntry{key: key, data: data})
		c.items[key] = elem
		c.curBytes += size
	}
	for c.curBytes > c.maxBytes && c.ll.Len() > 0 {
		tail := c.ll.Back()
		ent := tail.Value.(*thumbEntry)
		delete(c.items, ent.key)
		c.curBytes -= int64(len(ent.data))
		c.ll.Remove(tail)
	}
}

// GenerateThumbnail scales JPEG/PNG images to maxWidth using fast nearest/box sampling into JPEG bytes.
// For unsupported formats (e.g. WebP without CGO), returns (nil, false) so caller streams the original file.
func GenerateThumbnail(filePath string, maxWidth int) ([]byte, bool) {
	if maxWidth <= 0 {
		maxWidth = 360
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		return nil, false
	}

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, false
	}
	dstW, dstH := w, h
	if w > maxWidth {
		dstW = maxWidth
		dstH = h * maxWidth / w
		if dstH < 1 {
			dstH = 1
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if dstW == w && dstH == h {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	} else {
		for y := 0; y < dstH; y++ {
			srcY := b.Min.Y + y*h/dstH
			for x := 0; x < dstW; x++ {
				srcX := b.Min.X + x*w/dstW
				dst.Set(x, y, src.At(srcX, srcY))
			}
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 70}); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}
