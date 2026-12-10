package main

import (
	"strconv"
	"time"

	"github.com/brutella/hap/accessory"
)

// How long a scenario switch stays on in HomeKit after it was started.
var scenarioSwitchResetDelay = time.Second

// Switch exposes a boolean Calaos IO as a HomeKit switch.
//
// A scenario is momentary: turning the switch on starts it (sends "true"),
// and the switch turns itself off again, like the Calaos scenario does.
// Other IOs (var_bool, lights with a heater/boiler/pump style) keep their state.
type Switch struct {
	*accessory.Switch
	momentary bool
}

func NewSwitch(cio CalaosIO, id uint64) *Switch {
	acc := Switch{momentary: cio.GuiType == CalaosGuiTypeScenario}

	acc.Switch = accessory.NewSwitch(calaosInfo(cio))
	acc.Switch.Id = id

	acc.Update(&cio)

	acc.Switch.Switch.On.OnValueRemoteUpdate(func(on bool) {
		if acc.momentary {
			if on {
				sendSetState(cio.ID, "true")
				acc.resetLater()
			}
			return
		}
		sendSetState(cio.ID, strconv.FormatBool(on))
	})

	return &acc
}

func (acc *Switch) resetLater() {
	time.AfterFunc(scenarioSwitchResetDelay, func() {
		acc.Switch.Switch.On.SetValue(false)
	})
}

func (acc *Switch) Update(cio *CalaosIO) error {
	on, err := strconv.ParseBool(cio.State)
	if err != nil {
		return err
	}
	if acc.momentary {
		// A started scenario shows on briefly, then off.
		if on {
			acc.Switch.Switch.On.SetValue(true)
			acc.resetLater()
		}
		return nil
	}
	acc.Switch.Switch.On.SetValue(on)
	return nil
}

func (acc *Switch) AccessoryGet() *accessory.A {
	return acc.Switch.A
}

// Outlet exposes a light with the "outlet" style as a HomeKit outlet.
type Outlet struct {
	*accessory.Outlet
}

func NewOutlet(cio CalaosIO, id uint64) *Outlet {
	acc := Outlet{}

	acc.Outlet = accessory.NewOutlet(calaosInfo(cio))
	acc.Outlet.Id = id
	acc.Outlet.Outlet.OutletInUse.SetValue(true)

	acc.Update(&cio)

	acc.Outlet.Outlet.On.OnValueRemoteUpdate(func(on bool) {
		sendSetState(cio.ID, strconv.FormatBool(on))
	})

	return &acc
}

func (acc *Outlet) Update(cio *CalaosIO) error {
	on, err := strconv.ParseBool(cio.State)
	if err != nil {
		return err
	}
	acc.Outlet.Outlet.On.SetValue(on)
	return nil
}

func (acc *Outlet) AccessoryGet() *accessory.A {
	return acc.Outlet.A
}

func calaosInfo(cio CalaosIO) accessory.Info {
	model := cio.IoType
	if cio.Type != "" {
		model = cio.Type
	}
	return accessory.Info{
		Name:         cio.Name,
		SerialNumber: cio.ID,
		Manufacturer: "Calaos",
		Model:        model,
	}
}
