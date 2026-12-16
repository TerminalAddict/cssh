//go:build ignore

// Render the captured terminal text with a fixed palette and a repeatable timeline.
// Run through record.sh so the only inputs are its temporary demonstration files.
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"os"
	"os/exec"
	"strings"
)

const (
	width  = 1472
	height = 844
)
const (
	white = iota
	muted
	mint
	blue
	lime
	amber
	border
	rule
	shades = 24
)

var (
	palette          = color.Palette{color.RGBA{11, 17, 29, 255}}
	canvas, previous *image.Paletted
	movie            gif.GIF
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func initPalette() {
	for _, rgb := range []int{0xeaf2fc, 0x9eafc6, 0x16e1c0, 0x8dbfff, 0xdefb38, 0xffc570, 0x2d4057, 0x247568} {
		for n := 1; n <= shades; n++ {
			mix := func(base, value int) uint8 { return uint8(base + ((value&255)-base)*n/shades) }
			palette = append(palette, color.RGBA{mix(11, rgb>>16), mix(17, rgb>>8), mix(29, rgb), 255})
		}
	}
	palette = append(palette, color.Transparent)
	movie.Config = image.Config{ColorModel: palette, Width: width, Height: height}
}

// Ask ImageMagick for glyph coverage once per font, never once per frame.
type face struct {
	w, h int
	mask []byte
}

func font(size, w, h int, bold bool) face {
	name := "DejaVu-Sans-Mono"
	if bold {
		name += "-Bold"
	}
	var commands strings.Builder
	for ch := 33; ch < 127; ch++ {
		if ch == 39 || ch == 92 {
			continue
		}
		fmt.Fprintf(&commands, "text %d,%d '%c' ", (ch-32)*w, size, ch)
	}
	cmd := exec.Command("magick", "-size", fmt.Sprintf("%dx%d", 96*w, h), "xc:black",
		"-font", name, "-pointsize", fmt.Sprint(size), "-fill", "white",
		"-draw", commands.String(), "-depth", "8", "gray:-")
	cmd.Stderr = os.Stderr
	mask, err := cmd.Output()
	check(err)
	if len(mask) != 96*w*h {
		panic("invalid font mask")
	}
	return face{w, h, mask}
}

var small, strong, normal, bold face

func (f face) text(x, y, tone int, s string) int {
	for _, ch := range s {
		if ch < 32 || ch > 126 || ch == 39 || ch == 92 || x+f.w > width || y+f.h > height {
			panic(fmt.Sprintf("unexpected text or overflow at %d,%d in %q", x, y, s))
		}
		if ch != ' ' {
			for row := 0; row < f.h; row++ {
				offset := (row*96 + int(ch) - 32) * f.w
				for col, a := range f.mask[offset : offset+f.w] {
					if level := (int(a)*shades + 127) / 255; level > 0 {
						canvas.SetColorIndex(x+col, y+row, uint8(tone*shades+level))
					}
				}
			}
		}
		x += f.w
	}
	return x
}

func rect(x, y, w, h, tone int) {
	draw.Draw(canvas, image.Rect(x, y, x+w, y+h), image.NewUniform(palette[(tone+1)*shades]), image.Point{}, draw.Src)
}

// Keep only the changed rectangle. Pixels between simultaneous cursors are transparent.
func hold(delay int) {
	frame := canvas
	if previous != nil {
		dirty := image.Rectangle{Min: image.Pt(width, height)}
		for y := 0; y < height; y++ {
			a, b := canvas.Pix[y*width:(y+1)*width], previous.Pix[y*width:(y+1)*width]
			if bytes.Equal(a, b) {
				continue
			}
			left, right := 0, width
			for a[left] == b[left] {
				left++
			}
			for a[right-1] == b[right-1] {
				right--
			}
			dirty.Min.X = min(dirty.Min.X, left)
			dirty.Max.X = max(dirty.Max.X, right)
			dirty.Min.Y = min(dirty.Min.Y, y)
			dirty.Max.Y = y + 1
		}
		if dirty.Empty() {
			movie.Delay[len(movie.Delay)-1] += delay
			return
		}
		frame = image.NewPaletted(dirty, palette)
		for y := dirty.Min.Y; y < dirty.Max.Y; y++ {
			for x := dirty.Min.X; x < dirty.Max.X; x++ {
				i := y*width + x
				c := canvas.Pix[i]
				if c == previous.Pix[i] {
					c = uint8(len(palette) - 1)
				}
				frame.SetColorIndex(x, y, c)
			}
		}
	}
	movie.Image = append(movie.Image, frame)
	movie.Delay = append(movie.Delay, delay)
	movie.Disposal = append(movie.Disposal, gif.DisposalNone)
	previous = canvas
}

func screen(title string, tiled bool) {
	canvas = image.NewPaletted(image.Rect(0, 0, width, height), palette)
	rect(0, 79, width, 2, border)
	// A terminal prompt in the two colours of the cssh wordmark.
	bold.text(36, 21, mint, ">")
	rect(57, 49, 17, 4, lime)
	x := bold.text(96, 21, white, "cssh")
	status := "demo.db"
	tone := muted
	if tiled {
		x = bold.text(x, 21, mint, " --web")
		status = "Input synchronized"
		tone = lime
	}
	rect(x+28, 25, 2, 30, border)
	normal.text(x+58, 21, muted, title)
	x = width - 40 - len(status)*small.w
	strong.text(x, 24, tone, status)
	for i := 0; i < 4; i++ {
		rect(x-38+(i%2)*11, 29+(i/2)*11, 8, 8, tone)
	}
}

func lines(file string) []string {
	data, err := os.ReadFile(file)
	check(err)
	return strings.Split(strings.Trim(string(data), "\n"), "\n")
}

func find(rows []string, prefix string) int {
	for i, row := range rows {
		if strings.HasPrefix(row, prefix) {
			return i
		}
	}
	panic("missing output: " + prefix)
}

func prompt(f face, x, y int, s string) {
	user, cmd, _ := strings.Cut(s, ":~$")
	x = f.text(x, y, mint, user)
	x = f.text(x, y, blue, ":~")
	x = f.text(x, y, white, "$")
	f.text(x, y, white, cmd)
}

func local(title string, rows []string, cursor bool, delay int) {
	screen(title, false)
	const x = 46
	y := 109
	for _, s := range rows {
		switch {
		case strings.HasPrefix(s, "ops@"):
			if strings.Contains(s, ":~$") {
				prompt(bold, x, y, s)
			} else {
				bold.text(x, y, mint, s)
			}
		case strings.HasPrefix(s, "HOST ") || strings.HasPrefix(s, "# "):
			normal.text(x, y, muted, s)
		case strings.Contains(s, "_hosts"):
			name, note, _ := strings.Cut(s, "  ")
			right := bold.text(x, y, mint, name)
			if note != "" {
				normal.text(right+36, y, amber, note)
			}
		case s == "Groups", strings.HasPrefix(s, "  ClusterSSH"), strings.HasPrefix(s, "Saved."):
			bold.text(x, y, mint, s)
		case strings.Contains(s, " >"):
			left, right, _ := strings.Cut(s, ">")
			pos := normal.text(x, y, white, left)
			pos = bold.text(pos, y, mint, ">")
			bold.text(pos, y, lime, right)
		case strings.HasPrefix(s, "  -w, --web"):
			bold.text(x, y, lime, s)
		case strings.HasPrefix(s, "  -") || strings.HasPrefix(s, "      --"):
			option, rest, _ := strings.Cut(strings.TrimLeft(s, " "), "  ")
			pos := x + (len(s)-len(strings.TrimLeft(s, " ")))*normal.w
			pos = bold.text(pos, y, blue, option)
			normal.text(pos+2*normal.w, y, white, rest)
		case strings.HasPrefix(s, "web0") || strings.HasPrefix(s, "db0"):
			name, rest, _ := strings.Cut(s, " ")
			pos := bold.text(x, y, blue, name)
			normal.text(pos+normal.w, y, white, rest)
		default:
			normal.text(x, y, white, s)
		}
		y += 38
	}
	if cursor {
		rect(x+normal.w*len(rows[len(rows)-1])+2, y-34, 14, 29, lime)
	}
	hold(delay)
}

const lab = "ops@lab:~$ "

func typeLine(title string, above []string, p, text string, speed int) {
	for n := 0; n <= len(text); n++ {
		delay := speed + n%3
		if n == 0 {
			delay = 18
		}
		if n == len(text) {
			delay = 24
		}
		local(title, append(above, p+text[:n]), true, delay)
	}
}

func localDemo() {
	title := "Group shortcuts"
	typeLine(title, nil, lab, "cssh --help", 6)
	help := lines("help")
	excerpt := help[find(help, "Groups"):find(help, "Listing examples")]
	local(title, append([]string{lab + "cssh --help", "..."}, excerpt...), false, 190)

	title = "Host inventory"
	typeLine(title, nil, lab, "cssh -l", 6)
	local(title, append([]string{lab + "cssh -l", ""}, lines("list")...), false, 215)

	title = "Create a group"
	typeLine(title, nil, lab, "cssh manage", 6)
	menu := append([]string{lab + "cssh manage", ""}, lines("menu")...)
	menu[len(menu)-1] += " "
	local(title, menu, true, 96)
	local(title, append(menu[:len(menu)-1], "Choose > 2"), true, 30)
	saved := lines("saved")
	form := saved[find(saved, "# ") : find(saved, "Saved.")+1]
	rows := []string{lab + "cssh manage", ""}
	for _, s := range form {
		if p, answer, ok := strings.Cut(s, ">"); ok {
			if answer == "" {
				local(title, append(rows, s+" "), true, 28)
			} else {
				typeLine(title, rows, p+"> ", strings.TrimSpace(answer), 5)
			}
		}
		rows = append(rows, s)
	}
	local(title, rows, false, 93)

	title = "Add hosts to the group"
	cmd := "cssh group include web web01 web02 web03 web04"
	typeLine(title, nil, lab, cmd, 3)
	rows = append([]string{lab + cmd}, lines("membership-result")...)
	local(title, rows, false, 48)
	title = "The new shortcut appears in help"
	rows = append(rows, "")
	typeLine(title, rows, lab, "cssh --help", 4)
	updated := lines("updated")
	rows = append(rows, lab+"cssh --help", "...")
	rows = append(rows, updated[find(updated, "Groups"):find(updated, "  -w, --web")+1]...)
	local(title, rows, false, 95)
	title = "Preview the targets"
	rows = append(rows, "")
	typeLine(title, rows, lab, "cssh --dry-run --web", 5)
	rows = append(rows, lab+"cssh --dry-run --web")
	rows = append(rows, lines("targets")...)
	local(title, rows, false, 140)
	typeLine("Open four SSH panes", append(rows, ""), lab, "cssh --web", 7)
}

type pane struct {
	name string
	rows []string
}

func tiled(panes []pane, end, letters, delay int) {
	screen("4 tmux panes", true)
	rect(width/2-1, 81, 2, height-81, border)
	for i, p := range panes {
		x := 36 + (i%2)*width/2
		y := 100 + (i/2)*374
		pos := strong.text(x, y, mint, p.name)
		rect(pos+20, y+16, width/2-2*36-5*small.w-20, 2, rule)
		y += 48
		for row := 0; row <= end; row++ {
			s := p.rows[row]
			if row == end {
				prefix, cmd, _ := strings.Cut(s, "$ ")
				s = strings.TrimSuffix(prefix, "$") + "$ " + cmd[:letters]
			}
			switch {
			case strings.HasPrefix(s, "ops@"):
				prompt(strong, x, y, s)
			case strings.HasPrefix(s, "Filesystem"):
				small.text(x, y, muted, s)
			case strings.HasPrefix(s, "/dev/"):
				small.text(x, y, white, s)
				start := strings.IndexByte(s, '%') - 2
				strong.text(x+start*small.w, y, lime, s[start:start+3])
			default:
				small.text(x, y, white, s)
			}
			if row == end {
				rect(x+len(s)*small.w+1, y+4, 13, 25, lime)
			}
			y += 34
		}
	}
	hold(delay)
}

func main() {
	initPalette()
	small = font(25, 15, 33, false)
	strong = font(25, 15, 33, true)
	normal = font(28, 17, 37, false)
	bold = font(28, 17, 37, true)
	var panes []pane
	for _, info := range lines("panes") {
		name := strings.Fields(info)[1]
		rows := lines(name)
		if len(rows) != 8 || rows[1] != name || !strings.HasPrefix(rows[6], "/dev/vda1") {
			panic("unexpected pane text: " + strings.Join(rows, "\n"))
		}
		panes = append(panes, pane{name, rows})
	}
	// Start and finish on the same frame, including on static GIF previews.
	tiled(panes, 7, 0, 100)
	localDemo()
	for _, row := range []int{0, 2, 4} {
		_, cmd, _ := strings.Cut(panes[0].rows[row], "$ ")
		for n := 0; n <= len(cmd); n++ {
			delay := 8 + n%3
			if n == 0 {
				delay = 98
			}
			if n == len(cmd) {
				delay = 30
			}
			tiled(panes, row, n, delay)
		}
	}
	tiled(panes, 7, 0, 165)

	output, err := os.Create("demo.gif")
	check(err)
	check(gif.EncodeAll(output, &movie))
	check(output.Close())
	total := 0
	for _, d := range movie.Delay {
		total += d
	}
	fmt.Printf("demo/cssh.gif   %dx%d   %d frames   %.2f seconds\n", width, height, len(movie.Image), float64(total)/100)
}
