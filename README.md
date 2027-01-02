<img src="images/power-schedule.png" alt="Power Schedule icon" width="96" align="right">

# Power Schedule for MOS: scheduled shutdown, automatic power-on (RTC wake alarm) and wake-on-LAN

A power schedule plugin for [MOS](https://github.com/mos-nas/mos-releases) NAS servers, to save power at night:
**shut down on a schedule** at set times and **wake up again** by the hardware clock (the RTC alarm that `rtcwake`
also sets) or by **wake-on-LAN** (WoL). It waits while the server is busy (parity check, copies, virtual machines,
sign-ins). It never forces a power-off and never suspends.

## Why this plugin

A server that is used only in the evening runs all night for nobody. MOS 0.6.4 has no page to switch it off and on by the clock. A cron job that simply powers it off does not look whether a parity check, a copy or a virtual machine is still running.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/screenshot-1-dark.png">
  <img src="images/screenshot-1.png" alt="Power Schedule status: next switch-off and wake time, what is keeping the server on right now, and when it last went off and started">
</picture>

*You see when the server goes off next, and what is holding it on.*

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/screenshot-2-dark.png">
  <img src="images/screenshot-2.png" alt="Week settings: one switch-off and wake time for each weekday">
</picture>

*Off and wake times are set for each weekday.*

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/screenshot-3-dark.png">
  <img src="images/screenshot-3.png" alt="The reasons to wait: virtual machine, parity check, pool scrub, SnapRAID, file copies, the mover, updates and SSH sessions, each with its own switch">
</picture>

*It waits while something is still going on, and you choose what counts.*

**Not tested on real hardware:** waking by the clock and waking over the network. See [State](#state).

Request it answers: [mos-releases #39](https://github.com/mos-nas/mos-releases/issues/39).

## What it does

- A time to switch off and a time to wake for each weekday, on the 24-hour clock, ex. 23:00.
- Waking by the hardware clock, by wake-on-LAN for each wired network card, or both. Wake-on-LAN is
  set again at every start.
- Before switching off it waits for: running virtual machines, a parity check or rebuild, pool scrub,
  balance, replace or resilver, SnapRAID, file copies (rsync, the Backup plugin), the mover, updates
  and installations, SSH sign-ins, files open over SMB, and containers you choose. Each can be
  switched off. A program of the same name inside a container counts too.
- It waits up to a set time, then stays on that night and says so.
- A notification some minutes before, and a **Not tonight** button on the page.
- The wake alarm is set and read back **before** switching off. If that fails, the server stays on. So
  does a system that says its clock may not wake the machine.
- A wake counts from 5 minutes after switching off; an earlier one is taken for a later day.
- **Not tonight** holds for the night, also when the time is then moved by a few hours (under six).
- Anything you save while a switch-off is being prepared is taken into account a minute later.
- A record of when it went off, when it started again and when the wake was planned.

Everything is off after installation.

## What the BIOS must allow

- Waking by the clock: "Resume by RTC alarm" or "Power on by RTC".
- Waking over the network: "Wake on LAN" or "Power on by PCIe".
- "ErP" or "Deep sleep" off: with it on, a board that is off hears neither.

The **Try the alarm** button shows that the system keeps an alarm. Whether the board starts on it
only a real night shows: try the first one while you are near.

## What it does when something is wrong

| What | Then |
|---|---|
| A check cannot be answered (ex. SMB status fails) | It counts as a reason to wait, and the page says which. |
| The wake alarm or wake-on-LAN cannot be set | The server stays on and you are told. |
| The settings file is damaged | Nothing is switched off; one notification, and one when it is well again. The page offers to start again with empty settings. |
| The plugin's record (`state.json`) is damaged | Nothing is switched off until you delete it; one notification and the page say where it is. |
| The settings could not be read at the set time | That night is left out. |
| The hardware clock is in local time, or a little off | The alarm is counted from the hardware clock itself. |
| The time zone is changed | The times count in the new zone. |
| A chosen network card does not say what its wake-on-LAN is set to | It is left as it is, and the server stays on. |
| The clock is not set yet, or jumps | Nothing is switched off for times the jump passed over. |
| The server was off at the set time | That time is not made up for. |
| The server started less than 10 minutes ago | It waits. |
| The shutdown does not happen within 30 minutes | A notification; the clock gets back the alarm it had. |

The shutdown is the ordinary one of MOS (`/sbin/poweroff`). In MOS 0.6.4 it does not ask virtual
machines to shut down first, so leave "virtual machines" on as a reason to wait.

## State

Tested by automated tests on a made-up machine, and on MOS 0.6.4 in a test virtual machine: install,
the page, the virtual clock keeping the alarm, and a real switch-off by the schedule.

**Not tested:** waking by the clock and waking by wake-on-LAN on real hardware, and any use on a server
in service. The test virtual machine could not start itself again, and its network card has no
wake-on-LAN. Whether your board starts on the alarm or on a network packet is for your first night to show.

## Install

From the MOS hub, after adding the repository `https://github.com/luuvasara/mos-templates`.

## Develop

`./test.sh` runs the checks and tests in containers, against a made-up `/sys` and `/proc` and
stand-ins for every program, poweroff included. `./build.sh` makes the packages; the same commit
gives the same bytes. Both accept `BUILD_HOST=user@host`.

## Licence

GPL-2.0.
