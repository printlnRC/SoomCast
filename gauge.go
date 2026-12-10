package main

import (
	"fmt"
	"image/color"
	"math"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	gaugeStartAngle = 150 * math.Pi / 180
	gaugeSweepAngle = 240 * math.Pi / 180
	gaugeRedStart   = 0.88
)

var (
	gaugeTrackColor   = color.NRGBA{R: 67, G: 77, B: 91, A: 255}
	gaugeAccentColor  = color.NRGBA{R: 61, G: 185, B: 245, A: 255}
	gaugeWarningColor = color.NRGBA{R: 239, G: 75, B: 75, A: 255}
	gaugeTickColor    = color.NRGBA{R: 210, G: 218, B: 228, A: 255}
)

type usageGauge struct {
	widget.BaseWidget
	title     string
	value     float64
	available bool
}

func newUsageGauge(title string) *usageGauge {
	gauge := &usageGauge{title: title}
	gauge.ExtendBaseWidget(gauge)
	return gauge
}

func (g *usageGauge) SetValue(value float64) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		g.SetUnavailable()
		return
	}
	g.value = math.Max(0, math.Min(100, value))
	g.available = true
	g.Refresh()
}

func (g *usageGauge) SetUnavailable() {
	g.available = false
	g.Refresh()
}

func (g *usageGauge) CreateRenderer() fyne.WidgetRenderer {
	raster := canvas.NewRasterWithPixels(g.pixelAt)
	title := canvas.NewText(g.title, theme.Color(theme.ColorNameForeground))
	title.Alignment = fyne.TextAlignCenter
	title.TextSize = 12
	value := canvas.NewText("--", theme.Color(theme.ColorNameForeground))
	value.Alignment = fyne.TextAlignCenter
	value.TextSize = 18
	value.TextStyle.Bold = true

	return &usageGaugeRenderer{
		gauge:   g,
		raster:  raster,
		title:   title,
		value:   value,
		objects: []fyne.CanvasObject{raster, title, value},
	}
}

func (g *usageGauge) pixelAt(x, y, width, height int) color.Color {
	cx := float64(width) / 2
	cy := float64(height) * 0.70
	radius := math.Min(float64(width)*0.44, float64(height)*0.56)
	dx := float64(x) + 0.5 - cx
	dy := float64(y) + 0.5 - cy
	distance := math.Hypot(dx, dy)
	angle := math.Atan2(dy, dx)
	progress, onArc := gaugeAngleProgress(angle)

	if onArc && math.Abs(distance-radius) <= math.Max(3, float64(height)*0.035) {
		if progress >= gaugeRedStart {
			return gaugeWarningColor
		}
		if g.available && progress <= g.value/100 {
			return gaugeAccentColor
		}
		return gaugeTrackColor
	}

	if gaugeOnTick(distance, angle, radius) {
		return gaugeTickColor
	}

	if g.available {
		needleAngle := gaugeStartAngle + gaugeSweepAngle*g.value/100
		needleEndX := cx + math.Cos(needleAngle)*radius*0.72
		needleEndY := cy + math.Sin(needleAngle)*radius*0.72
		needleColor := gaugeAccentColor
		if g.value/100 >= gaugeRedStart {
			needleColor = gaugeWarningColor
		}
		if distanceToSegment(float64(x)+0.5, float64(y)+0.5, cx, cy, needleEndX, needleEndY) <= 1.5 {
			return needleColor
		}
	}
	if distance <= math.Max(3, float64(height)*0.025) {
		return gaugeTickColor
	}
	return color.NRGBA{}
}

func gaugeAngleProgress(angle float64) (float64, bool) {
	delta := math.Mod(angle-gaugeStartAngle, 2*math.Pi)
	if delta < 0 {
		delta += 2 * math.Pi
	}
	if delta > gaugeSweepAngle {
		return 0, false
	}
	return delta / gaugeSweepAngle, true
}

func gaugeOnTick(distance, angle, radius float64) bool {
	for tick := 0; tick <= 10; tick++ {
		tickAngle := gaugeStartAngle + gaugeSweepAngle*float64(tick)/10
		angleDelta := math.Mod(angle-tickAngle+math.Pi, 2*math.Pi)
		if angleDelta < 0 {
			angleDelta += 2 * math.Pi
		}
		angleDelta = math.Abs(angleDelta - math.Pi)
		if angleDelta*distance <= 1.2 && distance >= radius-9 && distance <= radius+1 {
			return true
		}
	}
	return false
}

func distanceToSegment(px, py, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	lengthSquared := dx*dx + dy*dy
	if lengthSquared == 0 {
		return math.Hypot(px-x1, py-y1)
	}
	position := ((px-x1)*dx + (py-y1)*dy) / lengthSquared
	position = math.Max(0, math.Min(1, position))
	return math.Hypot(px-(x1+position*dx), py-(y1+position*dy))
}

type usageGaugeRenderer struct {
	gauge   *usageGauge
	raster  *canvas.Raster
	title   *canvas.Text
	value   *canvas.Text
	objects []fyne.CanvasObject
}

func (r *usageGaugeRenderer) Destroy() {}

func (r *usageGaugeRenderer) Layout(size fyne.Size) {
	r.raster.Resize(size)
	r.title.Move(fyne.NewPos(0, 0))
	r.title.Resize(fyne.NewSize(size.Width, 18))
	r.value.Move(fyne.NewPos(0, size.Height*0.48))
	r.value.Resize(fyne.NewSize(size.Width, 28))
}

func (r *usageGaugeRenderer) MinSize() fyne.Size {
	return fyne.NewSize(145, 140)
}

func (r *usageGaugeRenderer) Objects() []fyne.CanvasObject {
	return r.objects
}

func (r *usageGaugeRenderer) Refresh() {
	r.title.Color = theme.Color(theme.ColorNameForeground)
	if r.gauge.available {
		r.value.Text = fmt.Sprintf("%.1f%%", r.gauge.value)
	} else {
		r.value.Text = "--"
	}
	r.value.Color = theme.Color(theme.ColorNameForeground)
	r.raster.Refresh()
	r.title.Refresh()
	r.value.Refresh()
}
