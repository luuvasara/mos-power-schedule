# Power schedule for MOS

A plugin for [MOS](https://github.com/mos-nas/mos-releases) NAS servers: **scheduled shutdown** at set
times and **automatic wake-up** by the hardware clock (the RTC alarm that `rtcwake` also sets) or **wake-on-LAN**.
It waits while the server is busy. It never forces a power-off and never suspends.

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
- The wake alarm is set and read back **before** switching off. If that fails, the server stays on.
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
| The settings file is damaged | Nothing is switched off; save the page again. |
| The hardware clock is in local time, or a little off | The alarm is counted from the hardware clock itself. |
| The clock is not set yet, or jumps | Nothing is switched off for times the jump passed over. |
| The server was off at the set time | That time is not made up for. |
| The server started less than 10 minutes ago | It waits. |
| The shutdown does not happen within 30 minutes | A notification; the wake alarm is withdrawn. |

The shutdown is the ordinary one of MOS (`/sbin/poweroff`). In MOS 0.6.4 it does not ask virtual
machines to shut down first, so leave "virtual machines" on as a reason to wait.

## State

Tested against a made-up machine only. Not yet tried on real hardware, so whether a board starts on
the alarm or on a network packet is for your first night to show.

## Install

From the MOS hub, after adding the repository `https://github.com/luuvasara/mos-templates`.

## Develop

`./test.sh` runs the checks and tests in containers, against a made-up `/sys` and `/proc` and
stand-ins for every program, poweroff included. `./build.sh` makes the packages; the same commit
gives the same bytes. Both accept `BUILD_HOST=user@host`.

## Licence

GPL-2.0.
