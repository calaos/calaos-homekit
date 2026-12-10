package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/brutella/hap/characteristic"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Captured from a ProxyClimate driving an ESPHome air conditioner.
const climateItemJSON = `{"id":"bureau_clim","type":"climate","gui_type":"climate","state":"off",
 "io_type":"inout","name":"Clim Bureau","visible":"true",
 "device":{"family":"climate","impl":"proxy",
  "capabilities":{"modes":["off","heat","cool","dry","fan_only"],
   "program":{"cool_levels":0,"heat_levels":10,"max_levels":10},
   "remote_temp":true,"reports_action":true,
   "target_temp":{"max":30.0,"min":16.0,"step":0.5,"unit":"°C"}},
  "state":{"action":"off","connected":false,"current_temp":18.0,"mode":"off",
   "program":{"enabled":true},"target_temp":19.0}}}`

func newTestClimate(t *testing.T) (*Climate, *CalaosIO, *[]string) {
	var cio CalaosIO
	require.NoError(t, json.Unmarshal([]byte(climateItemJSON), &cio))
	require.NotNil(t, cio.Device)

	sent := []string{}
	old := sendSetState
	sendSetState = func(id, value string) {
		assert.Equal(t, "bureau_clim", id)
		sent = append(sent, value)
	}
	t.Cleanup(func() { sendSetState = old })

	return NewClimate(cio, 777), &cio, &sent
}

func TestNewClimate(t *testing.T) {
	acc, _, _ := newTestClimate(t)
	a := acc.AccessoryGet()
	require.NotNil(t, a)
	assert.Equal(t, uint64(777), a.Id)
	assert.Equal(t, "Clim Bureau", a.Name())

	hc := acc.HeaterCooler
	assert.Equal(t, []int{hkTargetHeat, hkTargetCool}, hc.TargetHeaterCoolerState.ValidVals)
	assert.Equal(t, characteristic.ActiveInactive, hc.Active.Value())
	assert.Equal(t, hkCurrentInactive, hc.CurrentHeaterCoolerState.Value())
	assert.Equal(t, 18.0, hc.CurrentTemperature.Value())

	require.NotNil(t, acc.HeatingThreshold)
	require.NotNil(t, acc.CoolingThreshold)
	assert.Equal(t, 16.0, acc.HeatingThreshold.MinValue())
	assert.Equal(t, 30.0, acc.HeatingThreshold.MaxValue())
	assert.Equal(t, 0.5, acc.HeatingThreshold.StepValue())
	assert.Equal(t, 19.0, acc.HeatingThreshold.Value())
	assert.Equal(t, 19.0, acc.CoolingThreshold.Value())
}

func TestClimate_Update(t *testing.T) {
	acc, cio, _ := newTestClimate(t)
	hc := acc.HeaterCooler

	temp, target := 21.5, 22.0
	cio.State = "cool"
	cio.Device.State = CalaosClimateState{Mode: "cool", Action: "cooling", CurrentTemp: &temp, TargetTemp: &target}
	require.NoError(t, acc.Update(cio))
	assert.Equal(t, characteristic.ActiveActive, hc.Active.Value())
	assert.Equal(t, hkTargetCool, hc.TargetHeaterCoolerState.Value())
	assert.Equal(t, hkCurrentCooling, hc.CurrentHeaterCoolerState.Value())
	assert.Equal(t, 21.5, hc.CurrentTemperature.Value())
	assert.Equal(t, 22.0, acc.CoolingThreshold.Value())

	cio.Device.State = CalaosClimateState{Mode: "heat", Action: "idle"}
	require.NoError(t, acc.Update(cio))
	assert.Equal(t, hkTargetHeat, hc.TargetHeaterCoolerState.Value())
	assert.Equal(t, hkCurrentIdle, hc.CurrentHeaterCoolerState.Value())

	// dry has no HomeKit mode: active, last mode kept.
	cio.Device.State = CalaosClimateState{Mode: "dry", Action: "drying"}
	require.NoError(t, acc.Update(cio))
	assert.Equal(t, characteristic.ActiveActive, hc.Active.Value())
	assert.Equal(t, hkTargetHeat, hc.TargetHeaterCoolerState.Value())

	cio.Device.State = CalaosClimateState{Mode: "off", Action: "off"}
	require.NoError(t, acc.Update(cio))
	assert.Equal(t, characteristic.ActiveInactive, hc.Active.Value())
	assert.Equal(t, hkCurrentInactive, hc.CurrentHeaterCoolerState.Value())
}

func TestClimate_Commands(t *testing.T) {
	acc, cio, sent := newTestClimate(t)

	// Active restores the last heat/cool mode.
	cio.Device.State = CalaosClimateState{Mode: "cool"}
	require.NoError(t, acc.Update(cio))
	acc.HeaterCooler.Active.SetValueRequest(characteristic.ActiveInactive, fakeRemote())
	acc.HeaterCooler.Active.SetValueRequest(characteristic.ActiveActive, fakeRemote())
	acc.HeaterCooler.TargetHeaterCoolerState.SetValueRequest(hkTargetHeat, fakeRemote())
	acc.HeatingThreshold.SetValueRequest(20.5, fakeRemote())

	assert.Equal(t, []string{
		`{"mode":"off"}`,
		`{"mode":"cool"}`,
		`{"mode":"heat"}`,
		`{"target_temp":20.5}`,
	}, *sent)
}

func TestCurrentState(t *testing.T) {
	assert.Equal(t, hkCurrentInactive, currentState("off", "heating"))
	assert.Equal(t, hkCurrentInactive, currentState("", ""))
	assert.Equal(t, hkCurrentHeating, currentState("heat", "heating"))
	assert.Equal(t, hkCurrentIdle, currentState("heat", "idle"))
	assert.Equal(t, hkCurrentHeating, currentState("heat", ""))
	assert.Equal(t, hkCurrentCooling, currentState("cool", ""))
	assert.Equal(t, hkCurrentIdle, currentState("fan_only", "fan"))
}

func TestSetupCalaosHome_Climate(t *testing.T) {
	var cio CalaosIO
	require.NoError(t, json.Unmarshal([]byte(climateItemJSON), &cio))
	home = CalaosJsonMsgHome{}
	home.Data.Home = []CalaosHome{{Name: "Bureau", IOs: []CalaosIO{cio}}}
	accessories = make(map[uint64]CalaosAccessory)
	setupCalaosHome()
	require.Len(t, accessories, 1)
	for _, acc := range accessories {
		_, ok := acc.(*Climate)
		assert.True(t, ok)
	}
}

// A non-nil request makes hap treat the write as coming from a controller.
func fakeRemote() *http.Request {
	return httptest.NewRequest("PUT", "/characteristics", nil)
}
