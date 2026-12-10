package main

import (
	"math"
	"strconv"

	"github.com/brutella/hap/accessory"
	"github.com/brutella/hap/characteristic"
	"github.com/brutella/hap/service"
	"github.com/vcaesar/murmur"
)

// FanConfig groups the Calaos IOs of one fan into a single HomeKit fan.
// Calaos has no fan IO: a fan is usually an on/off output, an analog output
// for the speed and an on/off output for the direction. Only Power is required.
//
//	"Fans": [{"Name": "Ceiling fan", "Power": "io_56", "Speed": "io_57",
//	          "SpeedMax": 6, "Direction": "io_58"}]
type FanConfig struct {
	Name      string
	Power     string // light/var_bool IO: "true"/"false"
	Speed     string // analog_out IO, from SpeedMin to SpeedMax
	SpeedMin  int    // default 1
	SpeedMax  int    // default 100
	Direction string // light/var_bool IO: "true" is counter-clockwise (summer)
	// DirectionInverted makes "true" clockwise.
	DirectionInverted bool
}

func (fc FanConfig) ios() []string {
	ids := []string{fc.Power}
	if fc.Speed != "" {
		ids = append(ids, fc.Speed)
	}
	if fc.Direction != "" {
		ids = append(ids, fc.Direction)
	}
	return ids
}

// The accessory id must not collide with the one the power IO would get alone.
func (fc FanConfig) accessoryID() uint64 {
	return uint64(murmur.Sum32("fan:" + fc.Power))
}

// Fan exposes a FanConfig as a HomeKit fan (Fan v2 service).
// RotationSpeed goes from 0 (off) to SpeedMax, in steps of 1.
type Fan struct {
	*accessory.A
	Fan       *service.FanV2
	Speed     *characteristic.RotationSpeed
	Direction *characteristic.RotationDirection
	cfg       FanConfig
	on        bool
}

func NewFan(cfg FanConfig, id uint64) *Fan {
	if cfg.SpeedMin <= 0 {
		cfg.SpeedMin = 1
	}
	if cfg.SpeedMax <= cfg.SpeedMin {
		cfg.SpeedMax = 100
	}
	acc := Fan{cfg: cfg}

	info := accessory.Info{
		Name:         cfg.Name,
		SerialNumber: cfg.Power,
		Manufacturer: "Calaos",
		Model:        "fan",
	}
	acc.A = accessory.New(info, accessory.TypeFan)
	acc.A.Id = id

	acc.Fan = service.NewFanV2()
	acc.A.AddS(acc.Fan.S)

	acc.Fan.Active.OnValueRemoteUpdate(func(v int) {
		sendSetState(cfg.Power, strconv.FormatBool(v == characteristic.ActiveActive))
	})

	if cfg.Speed != "" {
		acc.Speed = characteristic.NewRotationSpeed()
		acc.Speed.SetMinValue(0)
		acc.Speed.SetMaxValue(float64(cfg.SpeedMax))
		acc.Speed.SetStepValue(1)
		acc.Fan.AddC(acc.Speed.C)
		acc.Speed.OnValueRemoteUpdate(func(v float64) {
			speed := int(math.Round(v))
			if speed <= 0 {
				sendSetState(cfg.Power, "false")
				return
			}
			if speed < cfg.SpeedMin {
				speed = cfg.SpeedMin
			}
			sendSetState(cfg.Speed, strconv.Itoa(speed))
			if !acc.on {
				sendSetState(cfg.Power, "true")
			}
		})
	}

	if cfg.Direction != "" {
		acc.Direction = characteristic.NewRotationDirection()
		acc.Fan.AddC(acc.Direction.C)
		acc.Direction.OnValueRemoteUpdate(func(v int) {
			ccw := v == characteristic.RotationDirectionCounterclockwise
			sendSetState(cfg.Direction, strconv.FormatBool(ccw != cfg.DirectionInverted))
		})
	}

	for _, ioID := range cfg.ios() {
		if cio := getIOFromId(ioID); cio != nil {
			acc.Update(cio)
		}
	}

	return &acc
}

// Update receives the changes of any of the fan's IOs.
func (acc *Fan) Update(cio *CalaosIO) error {
	switch cio.ID {
	case acc.cfg.Power:
		on, err := strconv.ParseBool(cio.State)
		if err != nil {
			return err
		}
		acc.on = on
		if on {
			acc.Fan.Active.SetValue(characteristic.ActiveActive)
		} else {
			acc.Fan.Active.SetValue(characteristic.ActiveInactive)
		}
	case acc.cfg.Speed:
		v, err := strconv.ParseFloat(cio.State, 64)
		if err != nil {
			return err
		}
		acc.Speed.SetValue(math.Max(0, math.Min(v, float64(acc.cfg.SpeedMax))))
	case acc.cfg.Direction:
		on, err := strconv.ParseBool(cio.State)
		if err != nil {
			return err
		}
		if on != acc.cfg.DirectionInverted {
			acc.Direction.SetValue(characteristic.RotationDirectionCounterclockwise)
		} else {
			acc.Direction.SetValue(characteristic.RotationDirectionClockwise)
		}
	}
	return nil
}

func (acc *Fan) AccessoryGet() *accessory.A {
	return acc.A
}
