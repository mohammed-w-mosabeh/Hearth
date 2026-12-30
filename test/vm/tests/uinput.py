"""A virtual keyboard with brightness keys and a virtual touchpad. Writes
/run/uinput.ready when both exist; does what is written to /run/uinput.do."""
import os
import time

from evdev import AbsInfo, UInput, ecodes as e

keys = UInput({e.EV_KEY: [e.KEY_A, e.KEY_BRIGHTNESSUP, e.KEY_BRIGHTNESSDOWN]}, name="test keys")
axis = AbsInfo(0, 0, 4000, 0, 0, 40)
pad = UInput(
    {e.EV_KEY: [e.BTN_LEFT, e.BTN_TOUCH, e.BTN_TOOL_FINGER, e.BTN_TOOL_DOUBLETAP],
     e.EV_ABS: [(e.ABS_X, axis), (e.ABS_Y, axis)]},
    name="test touchpad", input_props=[e.INPUT_PROP_POINTER])
time.sleep(1)
open("/run/uinput.ready", "w").close()


def press(dev, code):
    for v in (1, 0):
        dev.write(e.EV_KEY, code, v)
        dev.syn()
        time.sleep(0.05)


while True:
    time.sleep(0.2)
    try:
        do = open("/run/uinput.do").read().strip()
        os.unlink("/run/uinput.do")
    except FileNotFoundError:
        continue
    if do == "keys":
        press(keys, e.KEY_BRIGHTNESSUP)
        press(keys, e.KEY_BRIGHTNESSDOWN)
    elif do == "other":
        press(keys, e.KEY_A)
    elif do == "touch":
        pad.write(e.EV_KEY, e.BTN_TOUCH, 1)
        pad.write(e.EV_KEY, e.BTN_TOOL_FINGER, 1)
        for x in range(100, 1500, 100):
            pad.write(e.EV_ABS, e.ABS_X, x)
            pad.syn()
            time.sleep(0.02)
        pad.write(e.EV_KEY, e.BTN_TOOL_FINGER, 0)
        pad.write(e.EV_KEY, e.BTN_TOOL_DOUBLETAP, 1)
        pad.syn()
        press(pad, e.BTN_LEFT)
