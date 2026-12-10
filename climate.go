package main

import (
	"encoding/json"

	"github.com/brutella/hap/accessory"
	"github.com/brutella/hap/characteristic"
	"github.com/brutella/hap/service"
	log "github.com/sirupsen/logrus"
)

// CalaosDevice is the typed "device" object calaos_server publishes for a
// <calaos:device> item, in get_home and in every io_changed of the device.
// It is always sent whole: a client replaces its copy.
type CalaosDevice struct {
	Family       string                    `json:"family"`
	Impl         string                    `json:"impl"`
	Capabilities CalaosClimateCapabilities `json:"capabilities"`
	State        CalaosClimateState        `json:"state"`
}

type CalaosClimateCapabilities struct {
	Modes         []string          `json:"modes,omitempty"`
	TargetTemp    *CalaosTempBounds `json:"target_temp,omitempty"`
	ReportsAction bool              `json:"reports_action,omitempty"`
}

type CalaosTempBounds struct {
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
	Step float64 `json:"step"`
}

// Numbers are only present once the linked IO has a value.
type CalaosClimateState struct {
	Mode        string   `json:"mode,omitempty"`
	CurrentTemp *float64 `json:"current_temp,omitempty"`
	TargetTemp  *float64 `json:"target_temp,omitempty"`
	Action      string   `json:"action,omitempty"`
}

// Calaos climate modes and actions (ESPHome names).
const (
	ClimateModeOff  = "off"
	ClimateModeHeat = "heat"
	ClimateModeCool = "cool"
	ClimateModeAuto = "auto"
)

// HomeKit TargetHeaterCoolerState values.
const (
	hkTargetAuto = 0
	hkTargetHeat = 1
	hkTargetCool = 2
)

// HomeKit CurrentHeaterCoolerState values.
const (
	hkCurrentInactive = 0
	hkCurrentIdle     = 1
	hkCurrentHeating  = 2
	hkCurrentCooling  = 3
)

var climateModeToTarget = map[string]int{
	ClimateModeAuto: hkTargetAuto,
	ClimateModeHeat: hkTargetHeat,
	ClimateModeCool: hkTargetCool,
}

var climateTargetToMode = map[int]string{
	hkTargetAuto: ClimateModeAuto,
	hkTargetHeat: ClimateModeHeat,
	hkTargetCool: ClimateModeCool,
}

// Climate exposes a Calaos climate device as a HomeKit heater/cooler
// (shown as an air conditioner in the Home app).
//
// Calaos has a single setpoint (target_temp): both HomeKit thresholds mirror
// it and either one writes it. The dry and fan_only modes have no HomeKit
// equivalent: the accessory is then shown active, with its last heat/cool mode.
type Climate struct {
	*accessory.A
	HeaterCooler     *service.HeaterCooler
	HeatingThreshold *characteristic.HeatingThresholdTemperature
	CoolingThreshold *characteristic.CoolingThresholdTemperature
	ioID             string
	lastMode         string // last heat/cool/auto mode, restored by Active = 1
	defaultMode      string
}

func NewClimate(cio CalaosIO, id uint64) *Climate {
	acc := Climate{ioID: cio.ID}

	info := accessory.Info{
		Name:         cio.Name,
		SerialNumber: cio.ID,
		Manufacturer: "Calaos",
		Model:        cio.Type,
	}
	acc.A = accessory.New(info, accessory.TypeAirConditioner)
	acc.A.Id = id

	acc.HeaterCooler = service.NewHeaterCooler()
	acc.A.AddS(acc.HeaterCooler.S)
	acc.HeaterCooler.CurrentTemperature.SetMinValue(-50)
	acc.HeaterCooler.CurrentTemperature.SetMaxValue(100)
	acc.HeaterCooler.CurrentTemperature.SetStepValue(0.1)

	var caps CalaosClimateCapabilities
	if cio.Device != nil {
		caps = cio.Device.Capabilities
	}

	// Only offer the modes the device accepts. Without a "modes" capability
	// the device has no mode link: keep heat and cool so HomeKit stays usable.
	valid := []int{}
	for _, m := range []string{ClimateModeAuto, ClimateModeHeat, ClimateModeCool} {
		if len(caps.Modes) == 0 && m == ClimateModeAuto {
			continue
		}
		if len(caps.Modes) == 0 || contains(caps.Modes, m) {
			valid = append(valid, climateModeToTarget[m])
			if acc.defaultMode == "" || m == ClimateModeHeat {
				acc.defaultMode = m
			}
		}
	}
	if len(valid) == 0 {
		valid = []int{hkTargetHeat}
		acc.defaultMode = ClimateModeHeat
	}
	acc.HeaterCooler.TargetHeaterCoolerState.ValidVals = valid
	acc.HeaterCooler.TargetHeaterCoolerState.SetValue(valid[0])
	acc.lastMode = acc.defaultMode

	if caps.TargetTemp != nil {
		hasHeat := len(caps.Modes) == 0 || contains(caps.Modes, ClimateModeHeat) || contains(caps.Modes, ClimateModeAuto)
		hasCool := len(caps.Modes) == 0 || contains(caps.Modes, ClimateModeCool) || contains(caps.Modes, ClimateModeAuto)
		if hasHeat {
			acc.HeatingThreshold = characteristic.NewHeatingThresholdTemperature()
			setBounds(acc.HeatingThreshold.Float, caps.TargetTemp)
			acc.HeaterCooler.AddC(acc.HeatingThreshold.C)
			acc.HeatingThreshold.OnValueRemoteUpdate(acc.setTargetTemp)
		}
		if hasCool {
			acc.CoolingThreshold = characteristic.NewCoolingThresholdTemperature()
			setBounds(acc.CoolingThreshold.Float, caps.TargetTemp)
			acc.HeaterCooler.AddC(acc.CoolingThreshold.C)
			acc.CoolingThreshold.OnValueRemoteUpdate(acc.setTargetTemp)
		}
	}

	acc.Update(&cio)

	acc.HeaterCooler.Active.OnValueRemoteUpdate(func(v int) {
		if v == characteristic.ActiveInactive {
			acc.sendCommand(map[string]interface{}{"mode": ClimateModeOff})
		} else {
			acc.sendCommand(map[string]interface{}{"mode": acc.lastMode})
		}
	})

	acc.HeaterCooler.TargetHeaterCoolerState.OnValueRemoteUpdate(func(v int) {
		mode, ok := climateTargetToMode[v]
		if !ok {
			return
		}
		acc.lastMode = mode
		acc.sendCommand(map[string]interface{}{"mode": mode})
	})

	return &acc
}

func setBounds(f *characteristic.Float, b *CalaosTempBounds) {
	f.SetMinValue(b.Min)
	f.SetMaxValue(b.Max)
	if b.Step > 0 {
		f.SetStepValue(b.Step)
	}
	f.SetValue(b.Min)
}

func (acc *Climate) setTargetTemp(v float64) {
	acc.sendCommand(map[string]interface{}{"target_temp": v})
}

// sendCommand writes a partial JSON update to the device through set_state.
func (acc *Climate) sendCommand(cmd map[string]interface{}) {
	b, err := json.Marshal(cmd)
	if err != nil {
		log.Errorf("Failed to marshal climate command for %s: %v", acc.ioID, err)
		return
	}
	sendSetState(acc.ioID, string(b))
}

// sendSetState is replaced in tests.
var sendSetState = func(id, value string) {
	if websocketClient == nil {
		return
	}
	CalaosUpdate(CalaosIO{ID: id, State: value})
}

func (acc *Climate) Update(cio *CalaosIO) error {
	if cio.Device == nil {
		return nil
	}
	st := cio.Device.State
	hc := acc.HeaterCooler

	mode := st.Mode
	if mode == "" {
		mode = cio.State
	}
	if t, ok := climateModeToTarget[mode]; ok && containsInt(hc.TargetHeaterCoolerState.ValidVals, t) {
		acc.lastMode = mode
		hc.TargetHeaterCoolerState.SetValue(t)
	}

	if mode == ClimateModeOff || mode == "" {
		hc.Active.SetValue(characteristic.ActiveInactive)
	} else {
		hc.Active.SetValue(characteristic.ActiveActive)
	}

	hc.CurrentHeaterCoolerState.SetValue(currentState(mode, st.Action))

	if st.CurrentTemp != nil {
		hc.CurrentTemperature.SetValue(*st.CurrentTemp)
	}
	if st.TargetTemp != nil {
		if acc.HeatingThreshold != nil {
			acc.HeatingThreshold.SetValue(*st.TargetTemp)
		}
		if acc.CoolingThreshold != nil {
			acc.CoolingThreshold.SetValue(*st.TargetTemp)
		}
	}
	return nil
}

// currentState maps the Calaos action (or, without one, the mode) to
// CurrentHeaterCoolerState.
func currentState(mode, action string) int {
	if mode == ClimateModeOff || mode == "" {
		return hkCurrentInactive
	}
	switch action {
	case "heating":
		return hkCurrentHeating
	case "cooling":
		return hkCurrentCooling
	case "off":
		return hkCurrentInactive
	case "idle", "drying", "fan":
		return hkCurrentIdle
	}
	switch mode {
	case ClimateModeHeat:
		return hkCurrentHeating
	case ClimateModeCool:
		return hkCurrentCooling
	}
	return hkCurrentIdle
}

func (acc *Climate) AccessoryGet() *accessory.A {
	return acc.A
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
