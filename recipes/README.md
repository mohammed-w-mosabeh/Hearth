# Tabib recipes

One file per recipe, named `<id>.json`. A recipe says which machines it is
for, which finding of a probe it answers, and which typed steps fix it.
Nothing in a recipe is run: every field has a fixed shape, checked by
`internal/helper/fixd/fix`, and unknown fields are refused.

An administrator's own recipes go in `/etc/hearth/tabib/recipes/`, owned by
root and not writable by anyone else. A recipe there takes the place of a
shipped one with the same id.

```json
{
  "id": "touchpad-smbus",
  "version": 1,
  "title": "Let the touchpad use its faster connection",
  "match": {
    "dmi": { "sys_vendor": "LENOVO", "product_version": "ThinkPad*" },
    "kernel": ">=6.1 <7.0",
    "distro": "debian>=12"
  },
  "symptom": { "probe": "touchpad", "finding": "touchpad_missing" },
  "risk": "system",
  "takes": "reboot",
  "steps": [{ "modprobe_option": { "module": "psmouse", "options": "synaptics_intertouch=1" } }],
  "verify_probe": "touchpad",
  "sources": ["https://docs.kernel.org/"]
}
```

- `match`: every field is optional. In `dmi`, `*` and `?` work as in file
  names; the fields are `sys_vendor`, `product_name`, `product_version` and
  `board_name`.
- `symptom`: the probe, the finding code it reports and, for a missing
  package, the package's name.
- `risk`: `user`, `system`, or `boot` for a `kernel_param` step.
- `takes`: when the fix takes effect, `now`, `login` or `reboot`.
- `verify_probe`: the probe that must no longer report the finding.
- `sources`: where the fix is documented. Required.

## Steps

| Step | Fields | What it writes |
|---|---|---|
| `package_install` | `name` | Installs one package of the distribution. Undo removes only what the fix installed |
| `modprobe_option` | `module`, `options` | `/etc/modprobe.d/`, then the initramfs |
| `hwdb_entry` | `match`, `keys` | `/etc/udev/hwdb.d/`, then the hardware database |
| `udev_rule` | `match`, `set` | `/etc/udev/rules.d/`. No rule can start a program |
| `libinput_quirk` | `match`, `set` | A marked section in `/etc/libinput/local-overrides.quirks` |
| `audio_config` | `match`, `set` | `/etc/wireplumber/wireplumber.conf.d/` (WirePlumber 0.5 or newer) |
| `sysfs_setting` | `path`, `value` | `/etc/tmpfiles.d/`, and the value now. Only listed paths |
| `service_dropin` | `unit`, `set` | `/etc/systemd/system/<unit>.d/`. Only ordering, restart and timeouts |
| `kernel_param` | `param` | One kernel parameter, alone in its recipe. Tried for one start, kept after a passed check. GRUB: `/etc/default/grub.d/`; systemd-boot: `/etc/kernel/install.d/` |

A new shipped recipe also needs `tabib.recipe.<id>` in the two language
files; a test fails otherwise.
