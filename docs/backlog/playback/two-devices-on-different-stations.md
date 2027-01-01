# Two devices on one account cannot play different stations

**Status:** open, found in a review on 2027-01-01. connect's side was seen in a
test against a fake station, never on two real devices.

A session belongs to an account and has one relay
(`SessionState.radio_relay`). With station A on the phone and station B on the
computer, each start stops the other's relay. The player that lost it connects
again after a second, which stops the first one in turn: both stutter for as
long as both are on. Stopping the radio on one device also cuts off the other
when they play the same station.

## What could be done

- One relay per station and session for local players, ended when its last
  listener has left. The cast keeps a relay of its own.
- Titles, bitrate and the title log hang on the session as well
  (`_set_radio_title`) and would have to go by station.
- The smaller way, if one station per account is enough: tell the player that
  was replaced, so that it stops instead of connecting again.
