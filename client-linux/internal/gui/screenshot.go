package gui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"

	"github.com/BurntSushi/xgb"
	"github.com/BurntSushi/xgb/xproto"
	"golang.org/x/image/draw"

	"github.com/Jeisson005/omni-remote-control/client-linux/internal/executor"
)

// screenshotReply is the JSON the server expects (it also accepts bare base64
// from older agents).
type screenshotReply struct {
	ImageBase64  string  `json:"image_base64"`
	MIME         string  `json:"mime"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	ScreenWidth  int     `json:"screen_width"`
	ScreenHeight int     `json:"screen_height"`
	OffsetX      int     `json:"offset_x"`
	OffsetY      int     `json:"offset_y"`
	Scale        float64 `json:"scale"` // real pixels per image pixel
}

// captureX11 grabs the root window (all monitors) straight from the X server,
// optionally cropped to a region and downscaled to maxWidth.
func captureX11(payload map[string]interface{}) (*screenshotReply, error) {
	display := os.Getenv("DISPLAY")
	if display == "" {
		display = ":0"
	}
	conn, err := xgb.NewConnDisplay(display)
	if err != nil {
		return nil, fmt.Errorf("X11 connection: %w", err)
	}
	defer conn.Close()

	screen := xproto.Setup(conn).DefaultScreen(conn)
	sw, sh := int(screen.WidthInPixels), int(screen.HeightInPixels)

	x, _ := getInt(payload, "x")
	y, _ := getInt(payload, "y")
	w, hasW := getInt(payload, "width")
	h, hasH := getInt(payload, "height")
	if !hasW || w <= 0 {
		w = sw - x
	}
	if !hasH || h <= 0 {
		h = sh - y
	}
	r := image.Rect(x, y, x+w, y+h).Intersect(image.Rect(0, 0, sw, sh))
	if r.Empty() {
		return nil, fmt.Errorf("region outside the screen (%dx%d)", sw, sh)
	}

	reply, err := xproto.GetImage(conn, xproto.ImageFormatZPixmap, xproto.Drawable(screen.Root),
		int16(r.Min.X), int16(r.Min.Y), uint16(r.Dx()), uint16(r.Dy()), 0xffffffff).Reply()
	if err != nil {
		return nil, fmt.Errorf("GetImage: %w", err)
	}
	if len(reply.Data) < r.Dx()*r.Dy()*4 {
		return nil, fmt.Errorf("unsupported pixel format (depth %d)", reply.Depth)
	}

	// ZPixmap at depth 24/32 is BGRX, little-endian.
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for i := 0; i < r.Dx()*r.Dy(); i++ {
		img.Pix[i*4+0] = reply.Data[i*4+2]
		img.Pix[i*4+1] = reply.Data[i*4+1]
		img.Pix[i*4+2] = reply.Data[i*4+0]
		img.Pix[i*4+3] = 0xff
	}

	var out image.Image = img
	scale := 1.0
	maxWidth, hasMax := getInt(payload, "max_width")
	if !hasMax {
		maxWidth = 1600
	}
	if maxWidth > 0 && r.Dx() > maxWidth {
		scale = float64(r.Dx()) / float64(maxWidth)
		dst := image.NewRGBA(image.Rect(0, 0, maxWidth, int(float64(r.Dy())/scale+0.5)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
		out = dst
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, out); err != nil {
		return nil, err
	}
	return &screenshotReply{
		ImageBase64:  base64.StdEncoding.EncodeToString(buf.Bytes()),
		MIME:         "image/png",
		Width:        out.Bounds().Dx(),
		Height:       out.Bounds().Dy(),
		ScreenWidth:  sw,
		ScreenHeight: sh,
		OffsetX:      r.Min.X,
		OffsetY:      r.Min.Y,
		Scale:        scale,
	}, nil
}

func (g *GUIController) handleScreenshot(payload map[string]interface{}) *executor.ExecutionResult {
	rep, err := captureX11(payload)
	if err != nil {
		// Fallback for setups where the X server refuses GetImage.
		if res := g.handleScreenshotTool(); res.ExitCode == 0 {
			return res
		}
		return &executor.ExecutionResult{ExitCode: 1, Error: "screenshot failed: " + err.Error()}
	}
	data, _ := json.Marshal(rep)
	return &executor.ExecutionResult{ExitCode: 0, Output: string(data)}
}
