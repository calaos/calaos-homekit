package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/brutella/hap/accessory"
)

// LightRGB exposes a light_rgb IO as a HomeKit color bulb.
//
// Calaos publishes the color as "#RRGGBB" when on ("0" or black when off)
// and takes "true", "false" and "set #RRGGBB". HomeKit writes hue,
// saturation and brightness separately: each write sends the color built
// from the three current values.
type LightRGB struct {
	*accessory.ColoredLightbulb
	ioID string
}

func NewLightRGB(cio CalaosIO, id uint64) *LightRGB {
	acc := LightRGB{ioID: cio.ID}

	acc.ColoredLightbulb = accessory.NewColoredLightbulb(calaosInfo(cio))
	acc.ColoredLightbulb.Id = id

	acc.Update(&cio)

	lb := acc.ColoredLightbulb.Lightbulb
	lb.On.OnValueRemoteUpdate(func(on bool) {
		if on {
			sendSetState(acc.ioID, "true")
		} else {
			sendSetState(acc.ioID, "false")
		}
	})
	lb.Hue.OnValueRemoteUpdate(func(float64) { acc.sendColor() })
	lb.Saturation.OnValueRemoteUpdate(func(float64) { acc.sendColor() })
	lb.Brightness.OnValueRemoteUpdate(func(int) { acc.sendColor() })

	return &acc
}

func (acc *LightRGB) sendColor() {
	lb := acc.ColoredLightbulb.Lightbulb
	r, g, b := hsvToRGB(lb.Hue.Value(), lb.Saturation.Value(), float64(lb.Brightness.Value()))
	sendSetState(acc.ioID, fmt.Sprintf("set #%02X%02X%02X", r, g, b))
}

func (acc *LightRGB) Update(cio *CalaosIO) error {
	lb := acc.ColoredLightbulb.Lightbulb
	r, g, b, ok := parseHexColor(cio.State)
	if !ok || (r == 0 && g == 0 && b == 0) {
		lb.On.SetValue(false)
		return nil
	}
	h, s, v := rgbToHSV(r, g, b)
	lb.On.SetValue(true)
	lb.Hue.SetValue(h)
	lb.Saturation.SetValue(s)
	lb.Brightness.SetValue(int(math.Round(v)))
	return nil
}

func (acc *LightRGB) AccessoryGet() *accessory.A {
	return acc.ColoredLightbulb.A
}

func parseHexColor(s string) (r, g, b int, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) != 7 || s[0] != '#' {
		return 0, 0, 0, false
	}
	if _, err := fmt.Sscanf(s, "#%02x%02x%02x", &r, &g, &b); err != nil {
		return 0, 0, 0, false
	}
	return r, g, b, true
}

// rgbToHSV returns hue in [0,360), saturation and value in [0,100].
func rgbToHSV(r, g, b int) (h, s, v float64) {
	rf, gf, bf := float64(r)/255, float64(g)/255, float64(b)/255
	max := math.Max(rf, math.Max(gf, bf))
	min := math.Min(rf, math.Min(gf, bf))
	d := max - min
	v = max * 100
	if max > 0 {
		s = d / max * 100
	}
	if d == 0 {
		return 0, s, v
	}
	switch max {
	case rf:
		h = math.Mod((gf-bf)/d, 6)
	case gf:
		h = (bf-rf)/d + 2
	default:
		h = (rf-gf)/d + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	return h, s, v
}

// hsvToRGB takes hue in degrees, saturation and value in [0,100].
func hsvToRGB(h, s, v float64) (r, g, b int) {
	s /= 100
	v /= 100
	c := v * s
	hp := math.Mod(h, 360) / 60
	x := c * (1 - math.Abs(math.Mod(hp, 2)-1))
	var rf, gf, bf float64
	switch {
	case hp < 1:
		rf, gf = c, x
	case hp < 2:
		rf, gf = x, c
	case hp < 3:
		gf, bf = c, x
	case hp < 4:
		gf, bf = x, c
	case hp < 5:
		rf, bf = x, c
	default:
		rf, bf = c, x
	}
	m := v - c
	to := func(f float64) int { return int(math.Round((f + m) * 255)) }
	return to(rf), to(gf), to(bf)
}
