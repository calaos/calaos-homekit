package main

import (
	"testing"
	"time"

	"github.com/brutella/hap/characteristic"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcaesar/murmur"
)

type sentCmd struct{ id, value string }

func captureSetState(t *testing.T) *[]sentCmd {
	sent := []sentCmd{}
	old := sendSetState
	sendSetState = func(id, value string) { sent = append(sent, sentCmd{id, value}) }
	t.Cleanup(func() { sendSetState = old })
	return &sent
}

func TestSwitch_VarBool(t *testing.T) {
	sent := captureSetState(t)
	acc := NewSwitch(CalaosIO{ID: "intern_2", Name: "Mode Vacances", GuiType: "var_bool", State: "true"}, 1)
	on := acc.Switch.Switch.On

	assert.True(t, on.Value())
	require.NoError(t, acc.Update(&CalaosIO{ID: "intern_2", State: "false"}))
	assert.False(t, on.Value())

	on.SetValueRequest(true, fakeRemote())
	on.SetValueRequest(false, fakeRemote())
	assert.Equal(t, []sentCmd{{"intern_2", "true"}, {"intern_2", "false"}}, *sent)
}

func TestSwitch_ScenarioIsMomentary(t *testing.T) {
	sent := captureSetState(t)
	old := scenarioSwitchResetDelay
	scenarioSwitchResetDelay = 10 * time.Millisecond
	t.Cleanup(func() { scenarioSwitchResetDelay = old })

	acc := NewSwitch(CalaosIO{ID: "input_86", Name: "Cinéma", GuiType: "scenario", State: "false"}, 2)
	on := acc.Switch.Switch.On
	assert.False(t, on.Value())

	on.SetValueRequest(true, fakeRemote())
	assert.Equal(t, []sentCmd{{"input_86", "true"}}, *sent)
	assert.Eventually(t, func() bool { return !on.Value() }, time.Second, 5*time.Millisecond)

	// Turning it off does nothing: a scenario is not stopped from HomeKit.
	on.SetValueRequest(false, fakeRemote())
	assert.Len(t, *sent, 1)

	// Started from elsewhere: on, then off again.
	require.NoError(t, acc.Update(&CalaosIO{ID: "input_86", State: "true"}))
	assert.True(t, on.Value())
	assert.Eventually(t, func() bool { return !on.Value() }, time.Second, 5*time.Millisecond)
}

func TestOutlet(t *testing.T) {
	sent := captureSetState(t)
	acc := NewOutlet(CalaosIO{ID: "output_47", Name: "Carillon", GuiType: "light", IoStyle: "outlet", State: "false"}, 3)
	assert.False(t, acc.Outlet.Outlet.On.Value())
	require.NoError(t, acc.Update(&CalaosIO{ID: "output_47", State: "true"}))
	assert.True(t, acc.Outlet.Outlet.On.Value())
	acc.Outlet.Outlet.On.SetValueRequest(false, fakeRemote())
	assert.Equal(t, []sentCmd{{"output_47", "false"}}, *sent)
}

func TestLightRGB(t *testing.T) {
	sent := captureSetState(t)
	acc := NewLightRGB(CalaosIO{ID: "io_9", Name: "Lampe Nuage", GuiType: "light_rgb", State: "#FF6A19"}, 4)
	lb := acc.ColoredLightbulb.Lightbulb

	assert.True(t, lb.On.Value())
	assert.InDelta(t, 21.1, lb.Hue.Value(), 0.1)
	assert.InDelta(t, 90.2, lb.Saturation.Value(), 0.1)
	assert.Equal(t, 100, lb.Brightness.Value())

	for _, off := range []string{"0", "#000000", "false", ""} {
		require.NoError(t, acc.Update(&CalaosIO{ID: "io_9", State: off}))
		assert.False(t, lb.On.Value(), off)
	}

	lb.On.SetValueRequest(true, fakeRemote())
	lb.Hue.SetValueRequest(120.0, fakeRemote())
	lb.Saturation.SetValueRequest(100.0, fakeRemote())
	lb.Brightness.SetValueRequest(50, fakeRemote())
	assert.Equal(t, []sentCmd{
		{"io_9", "true"},
		{"io_9", "set #19FF19"}, // hue 120 with the saturation (90.2) still from #FF6A19
		{"io_9", "set #00FF00"},
		{"io_9", "set #008000"},
	}, *sent)
}

func TestColorConversions(t *testing.T) {
	for _, c := range [][3]int{{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {255, 106, 25}, {18, 52, 86}, {255, 255, 255}} {
		h, s, v := rgbToHSV(c[0], c[1], c[2])
		r, g, b := hsvToRGB(h, s, v)
		assert.Equal(t, c, [3]int{r, g, b})
	}
	_, _, _, ok := parseHexColor("rgb(1,2,3)")
	assert.False(t, ok)
}

func setupFanHome(t *testing.T) {
	home = CalaosJsonMsgHome{}
	home.Data.Home = []CalaosHome{{Name: "Palier", IOs: []CalaosIO{
		{ID: "io_54", Name: "Lumière Palier", GuiType: "light", State: "false", Visible: "true"},
		{ID: "io_56", Name: "Ventilateur", GuiType: "light", State: "true", Visible: "true"},
		{ID: "io_57", Name: "Vitesse", GuiType: "analog_out", State: "3", Visible: "true"},
		{ID: "io_58", Name: "Sens", GuiType: "light", State: "false", Visible: "true"},
	}}}
	config = Configuration{Fans: []FanConfig{{Name: "Ventilateur Palier", Power: "io_56", Speed: "io_57", SpeedMax: 6, Direction: "io_58"}}}
	accessories = make(map[uint64]CalaosAccessory)
	t.Cleanup(func() { config = Configuration{} })
}

func TestFan_SetupGroupsIOs(t *testing.T) {
	setupFanHome(t)
	setupCalaosHome()

	// The light stays alone, the three fan IOs become one fan.
	require.Len(t, accessories, 2)
	fan, ok := accessories[config.Fans[0].accessoryID()].(*Fan)
	require.True(t, ok)
	assert.Equal(t, "Ventilateur Palier", fan.A.Name())
	assert.Equal(t, characteristic.ActiveActive, fan.Fan.Active.Value())
	assert.Equal(t, 3.0, fan.Speed.Value())
	assert.Equal(t, 6.0, fan.Speed.MaxValue())
	assert.Equal(t, characteristic.RotationDirectionClockwise, fan.Direction.Value())
	_, lightAlone := accessories[uint64(murmur.Sum32("io_54"))]
	assert.True(t, lightAlone)

	// Events of the grouped IOs reach the fan.
	require.NoError(t, handleEventMessage([]byte(`{"msg":"event","data":{"type_str":"io_changed","data":{"id":"io_58","state":"true"}}}`)))
	assert.Equal(t, characteristic.RotationDirectionCounterclockwise, fan.Direction.Value())
	require.NoError(t, handleEventMessage([]byte(`{"msg":"event","data":{"type_str":"io_changed","data":{"id":"io_57","state":"5"}}}`)))
	assert.Equal(t, 5.0, fan.Speed.Value())
}

func TestFan_Commands(t *testing.T) {
	setupFanHome(t)
	sent := captureSetState(t)
	fan := NewFan(config.Fans[0], 9)
	fan.on = false
	fan.Fan.Active.SetValue(characteristic.ActiveInactive)

	fan.Speed.SetValueRequest(4.0, fakeRemote())
	fan.Speed.SetValueRequest(0.0, fakeRemote())
	fan.Fan.Active.SetValueRequest(characteristic.ActiveActive, fakeRemote())
	fan.Direction.SetValueRequest(characteristic.RotationDirectionCounterclockwise, fakeRemote())
	assert.Equal(t, []sentCmd{
		{"io_57", "4"}, {"io_56", "true"},
		{"io_56", "false"},
		{"io_56", "true"},
		{"io_58", "true"},
	}, *sent)
}

func TestSetupCalaosHome_NewTypes(t *testing.T) {
	config = Configuration{}
	home = CalaosJsonMsgHome{}
	home.Data.Home = []CalaosHome{{Name: "Maison", IOs: []CalaosIO{
		{ID: "s1", Name: "Cinéma", GuiType: "scenario", State: "false", Visible: "true"},
		{ID: "b1", Name: "Vacances", GuiType: "var_bool", State: "false", Visible: "true"},
		{ID: "r1", Name: "Nuage", GuiType: "light_rgb", State: "0", Visible: "true"},
		{ID: "o1", Name: "Carillon", GuiType: "light", IoStyle: "outlet", State: "false", Visible: "true"},
		{ID: "h1", Name: "Poêle", GuiType: "light", IoStyle: "heater", State: "false", Visible: "true"},
		{ID: "x1", Name: "Caché", GuiType: "scenario", State: "false", Visible: "false"},
	}}}
	accessories = make(map[uint64]CalaosAccessory)
	setupCalaosHome()

	types := map[string]string{}
	for _, acc := range accessories {
		a := acc.AccessoryGet()
		switch acc.(type) {
		case *Switch:
			types[a.Name()] = "switch"
		case *LightRGB:
			types[a.Name()] = "rgb"
		case *Outlet:
			types[a.Name()] = "outlet"
		}
	}
	assert.Equal(t, map[string]string{
		"Cinéma": "switch", "Vacances": "switch", "Poêle": "switch",
		"Nuage": "rgb", "Carillon": "outlet",
	}, types)
}
