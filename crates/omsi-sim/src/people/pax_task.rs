//! Passengers' tasks (sub_62e42c): setting one up and what each task does every frame.

use super::entry_doors::EntryDoors;
use super::pax_stops::entry_on_platform;
use super::*;

const SHORT_RIDE_KM: f32 = 3.0;

pub(super) fn short_ride(dest: Option<&str>, ride_km: f32) -> bool {
    dest.is_none() && ride_km > 0.0 && ride_km < SHORT_RIDE_KM
}

// A direct connection must have loaded walking ground all the way, not just a clear ray
// above a fence. Keep unsupported stairs/gaps out until actual pavement routing is added.
fn connection_walkable(
    from: DVec3,
    to: DVec3,
    height: impl Fn(f64, f64, f64) -> Option<f64>,
) -> bool {
    if !from.is_finite() || !to.is_finite() || (to - from).length_squared() > 80.0 * 80.0 {
        return false;
    }
    let steps = ((to - from).truncate().length() / 2.0)
        .ceil()
        .clamp(1.0, 40.0) as usize;
    let mut z = from.z;
    for step in 1..=steps {
        let point = from.lerp(to, step as f64 / steps as f64);
        let Some(next) = height(point.x, point.y, z) else {
            return false;
        };
        if !next.is_finite() || (next - z).abs() > 0.6 || (next - point.z).abs() > 1.0 {
            return false;
        }
        z = next;
    }
    (z - to.z).abs() <= 0.6
}

impl PeopleSim {
    /// sub_62e42c: a new task and what it starts with.
    pub fn set_task(
        &mut self,
        i: usize,
        t: Task,
        buses: &[BusNow],
        bus_ix: &HashMap<BusId, usize>,
        world: &dyn World,
    ) {
        if self.pax(i).is_none_or(|p| p.task == t) {
            return;
        }
        if t==Task::InBusToExit && self.wheelchairs.request_alight(self.people[i].id) { return; }
        // Inspectors have their own BCS lifecycle. An ordinary alighting task
        // would release their reserved seat and press the stop button.
        if t == Task::InBusToExit && self.pax(i).is_some_and(|p| p.inspector) {
            return;
        }
        if debug_pax() {
            log::info!(
                "t={:.1} pax {} {} -> {}",
                self.time,
                self.people[i].label(),
                self.pax(i).unwrap().task.name(),
                t.name()
            );
        }
        let seatheight = self.people[i].ty.def.seat_height;
        let wheelchair=self.wheelchairs.is_chair(self.people[i].id);
        self.pax_mut(i).unwrap().task = t;
        match t {
            Task::WaitingForBus => {
                let (stop, spot) = {
                    let p = self.pax(i).unwrap();
                    (p.stop, p.spot)
                };
                let sp = stop
                    .zip(spot)
                    .and_then(|(s, k)| self.stops.get(&s).and_then(|s| s.spots.get(k)).cloned());
                let p = self.pax_mut(i).unwrap();
                p.st = 0;
                match sp {
                    Some(sp) if sp.height != 0.0 && !wheelchair => {
                        p.seat_h = sp.height;
                        p.pos = sp.pos - DVec3::Z * seatheight as f64;
                        p.yaw = sp.face.to_radians();
                        p.pax_state = 2.0;
                    }
                    Some(sp) => {
                        p.pos = sp.pos-DVec3::Z*if wheelchair{sp.height as f64}else{0.0};
                        p.yaw = sp.face.to_radians();
                        p.pax_state = 0.0;
                    }
                    None => p.pax_state = 0.0,
                }
            }
            Task::ToBus => {
                let (stop, spot) = {
                    let p = self.pax(i).unwrap();
                    (p.stop, p.spot)
                };
                if let (Some(s), Some(k)) = (stop, spot) {
                    self.free_spot(s, k);
                }
                let gather = stop.and_then(|s| self.stops.get(&s)).map(|s| s.gather);
                let p = self.pax_mut(i).unwrap();
                p.spot = None;
                if let Some(g) = gather {
                    p.target = g;
                }
                p.target_bus = false;
                p.st = 1;
                p.pax_state = 1.0;
            }
            Task::WalkingToBus => {
                let (stop, spot) = {
                    let p = self.pax(i).unwrap();
                    (p.stop, p.spot)
                };
                if let (Some(s), Some(k)) = (stop, spot) {
                    self.free_spot(s, k);
                }
                self.pax_mut(i).unwrap().spot = None;
                self.choose_entry(i, buses, bus_ix);
                let p = self.pax_mut(i).unwrap();
                p.target_bus = true;
                p.st = 1;
                p.pax_state = 1.0;
            }
            Task::InBusToPlace => {
                let bus = self.pax(i).unwrap().bus;
                let Some(bn) = bus.and_then(|b| bus_ix.get(&b).map(|k| &buses[*k])) else {
                    return;
                };
                let km = self.odometer.get(&bn.id).copied().unwrap_or(0.0);
                let detailed = bn.id == BusId::Player;
                let all = bn.cabin.all_points();
                // The riders of any bus walk in to their places along its paths, the way those
                // of the player's do (Omsi.exe has them at their places at once, which looks
                // like a jump in the saloon of a bus passing at a stop): to the place reserved,
                // when the bus has paths to it. Without them, or without a place, at once.
                let place_pt = self
                    .pax(i)
                    .unwrap()
                    .seat
                    .and_then(|k| bn.cabin.seats.get(k))
                    .and_then(|s| bn.cabin.omsi_nearest(s.pos, &all, false, true, None, None));
                let p = self.pax_mut(i).unwrap();
                p.pax_state = 1.0;
                p.km_start = km;
                p.door = None;
                // into the bus's frame
                let local = bn.to_local(p.pos);
                p.yaw = wrap(p.yaw - bn.heading_at(local).to_radians());
                p.pos = local.as_dvec3();
                p.inside = Some(bn.id);
                p.target_bus = true;
                p.pt = bn.cabin.omsi_nearest(local, &all, false, false, None, None);
                p.st = 5;
                if debug_pax() && !detailed {
                    log::info!(
                        "pax boards bus {:?}: place {:?} (path point {:?}), doorway point {:?}, {} path points",
                        bn.id,
                        p.seat,
                        place_pt,
                        p.pt,
                        all.len()
                    );
                }
                if !detailed && (place_pt.is_none() || p.pt.is_none()) {
                    // no way to the place: at it at once (sub_62a358 + task 7)
                    self.set_task(i, Task::SittingInBus, buses, bus_ix, world);
                    return;
                }
                if !detailed {
                    // (the tickets are the player's affair: the others of the town have theirs)
                    p.ticket = TICKET_NONE;
                }
                let ticket = p.ticket;
                match ticket {
                    TICKET_STAMP => {
                        p.stamper = bn.cabin.nearest_stamper(local);
                        p.pt_target = p.stamper.and_then(|k| bn.cabin.stampers[k].0);
                    }
                    TICKET_BUY => {
                        p.pt_target = bn.cabin.in_group(
                            vec![bn.cabin.sale.and_then(|s| s.0)],
                            bn.cabin.group_at(p.pt),
                        )[0]
                    }
                    _ => self.route_to_place(i, bn),
                }
                let p = self.pax_mut(i).unwrap();
                if p.pt_target.is_none() {
                    // (no path point at the device: straight on to the place)
                    p.ticket = TICKET_NONE;
                    self.route_to_place(i, bn);
                }
            }
            Task::InBusToExit => {
                let now = self.time;
                self.pax_mut(i).unwrap().door_since = Some(now);
                self.pax_mut(i).unwrap().reaction_stop = None;
                self.pax_mut(i).unwrap().reaction_exit = None;
                self.pax_mut(i).unwrap().reaction_missed_spoken = false;
                let bus = self.pax(i).unwrap().bus.or(self.pax(i).unwrap().inside);
                let Some(bn) = bus.and_then(|b| bus_ix.get(&b).map(|k| &buses[*k])) else {
                    return;
                };
                // the stop button: the player's bus gets it here, a timetable bus its own
                // request (the app presses `int_haltewunsch` on it)
                match bn.id {
                    BusId::Player => self.stop_request = true,
                    BusId::Ai(id) => {
                        if !self.ai_stop_requests.contains(&id) {
                            self.ai_stop_requests.push(id);
                        }
                    }
                }
                let seat = self.pax(i).unwrap().seat;
                let all = bn.cabin.all_points();
                let from = seat
                    .and_then(|k| bn.cabin.seats.get(k))
                    .map(|s| s.pos)
                    .unwrap_or(self.pax(i).unwrap().pos.as_vec3());
                let start = bn.cabin.omsi_nearest(from, &all, false, true, None, None);
                let exits = bn.cabin.exit_points();
                let p = self.pax_mut(i).unwrap();
                p.pax_state = 1.0;
                p.pt = start;
                if let Some(q) = start.and_then(|k| bn.cabin.graph.points.get(k)) {
                    p.pos = q.as_dvec3();
                }
                let here = p.pos.as_vec3();
                // the nearest exit (sub_62a49c / sub_62a5a8), of the sections they are in
                let exits = bn.cabin.in_group(exits, bn.cabin.group_at(start));
                p.pt_target = bn
                    .cabin
                    .omsi_nearest(here, &exits, false, false, None, None);
                p.door = p
                    .pt_target
                    .and_then(|t| exits.iter().position(|e| *e == Some(t)));
                if let Some(d) = p.door {
                    if let Some((_, x)) = self.pax_req.get_mut(&bn.id) {
                        if let Some(r) = x.get_mut(d) {
                            *r = true;
                        }
                    }
                }
                let p = self.pax_mut(i).unwrap();
                p.st = 5;
                if let Some(k) = p.seat.take() {
                    self.free_seat(bn.id, k);
                }
            }
            Task::WalkingToBusstop => {
                let r = self.rand_f() as f32;
                let stop = self.pax(i).unwrap().stop;
                {
                    let p = self.pax_mut(i).unwrap();
                    p.short = false;
                    p.door = None;
                    p.ride_km = r * 19.0 + 1.0;
                }
                // a free waiting place (sub_61fed0)
                let spot = match (stop, self.pax(i).unwrap().spot) {
                    (_, Some(k)) => Some(k),
                    (Some(s), None) => self.take_spot(s),
                    _ => None,
                };
                let sp = stop
                    .zip(spot)
                    .and_then(|(s, k)| self.stops.get(&s).and_then(|s| s.spots.get(k)).cloned());
                let stop_pos = stop.and_then(|s| self.stops.get(&s)).map(|s| s.pos);
                // (no place free: at the stop's point - spread along the kerb by who they
                // are, or everybody without a place stood in one another there)
                let along = ((self.people[i].id % 7) as f64 - 3.0) * 0.7;
                let fwd = stop
                    .and_then(|s| self.stops.get(&s))
                    .map(|s| {
                        let h = s.heading.to_radians();
                        DVec3::new(h.sin(), h.cos(), 0.0)
                    })
                    .unwrap_or(DVec3::ZERO);
                let stop_pos = stop_pos.map(|q| q + fwd * along);
                let p = self.pax_mut(i).unwrap();
                p.spot = spot;
                p.target_bus = false;
                match sp {
                    Some(sp) => {
                        // a seat: in front of it, the hip at its height (0x62e5d1)
                        let mut tgt = sp.pos;
                        tgt.z = place_floor(&sp, stop_pos.map(|s| s.z).unwrap_or(tgt.z));
                        p.target = tgt;
                        p.target_yaw = sp.face.to_radians();
                    }
                    None => {
                        if let Some(sp) = stop_pos {
                            p.target = sp;
                        }
                        p.target_yaw = 0.0;
                    }
                }
                p.st = 1;
            }
            Task::SittingInBus => {
                let bus = self.pax(i).unwrap().inside;
                let Some(bn) = bus.and_then(|b| bus_ix.get(&b).map(|k| &buses[*k])) else {
                    return;
                };
                let seat = self
                    .pax(i)
                    .unwrap()
                    .seat
                    .and_then(|k| bn.cabin.seats.get(k))
                    .cloned();
                let p = self.pax_mut(i).unwrap();
                p.st = 0;
                if let Some(s) = seat {
                    if s.seated {
                        p.seat_h = s.height;
                        p.pos = (s.pos - Vec3::Z * seatheight).as_dvec3();
                        p.pax_state = 2.0;
                    } else {
                        p.pos = s.pos.as_dvec3();
                        p.pax_state = 0.0;
                    }
                    p.yaw = (s.rot as f64).to_radians();
                }
                p.room = OUTSIDE_ROOM;
                p.reach = false;
                p.look_driver = false;
            }
            Task::Nothing => {}
        }
    }

    /// sub_625b98: the entry to walk to, every frame on the way (the nearest open one or
    /// one with a button; one selling tickets for a buyer), and its index for the request.
    pub fn choose_entry(&mut self, i: usize, buses: &[BusNow], bus_ix: &HashMap<BusId, usize>) {
        let p = self.pax(i).unwrap().clone();
        let Some(bn) = p.bus.and_then(|b| bus_ix.get(&b).map(|k| &buses[*k])) else {
            return;
        };
        let here = match p.inside {
            Some(_) => p.pos.as_vec3(),
            None => bn.to_local(p.pos),
        };
        // (the doors of the sections of the place reserved)
        let group = p.seat.and_then(|k| bn.cabin.seats.get(k)).map(|s| s.group);
        let side = p
            .stop
            .and_then(|stop| self.preferred_entry_side(stop, bn, p.pos));
        // Never select the opposite doors just because they are closer or open:
        // on central BRT platforms this sent people straight through the bus.
        // (#3124) the doors the player's bus lets the passengers in through, and none
        // other - a line boarding at the front door only leaves the rest of them shut to
        // the people, however near or however open they are. AI and remote buses keep
        // their own door choices.
        let is_player = bn.id == BusId::Player;
        let doors = self.entry_doors;
        let entry_count = bn.cabin.entries.len();
        let group_entries = bn.cabin.in_group(bn.cabin.entry_points(), group);
        let has_allowed = group_entries.iter().enumerate().any(|(k, point)| {
            point.is_some()
                && bn
                    .cabin
                    .entries
                    .get(k)
                    .is_some_and(|door| entry_on_platform(side, door.side))
                && doors.allows(k, entry_count)
        });
        let list: Vec<_> = group_entries
            .into_iter()
            .enumerate()
            .map(|(k, point)| {
                if bn
                    .cabin
                    .entries
                    .get(k)
                    .is_some_and(|door| entry_on_platform(side, door.side))
                    && (!is_player || !has_allowed || doors.allows(k, entry_count))
                {
                    point
                } else {
                    None
                }
            })
            .collect();
        let flags = bn.cabin.entry_flags();
        let open: Vec<bool> = (0..list.len())
            .map(|k| bn.entry_open.get(k).copied().unwrap_or(false))
            .collect();
        let is_buying = p.ticket == TICKET_BUY;
        // A buyer skips the `{noticketsale}` doors only as `omsi_nearest` does (sub_625b98
        // asks sub_72506c to avoid them for a passenger in state 3): with every door that sells shut and no
        // button, Omsi.exe searches again without it and the buyer walks to an open door
        // that sells none (#3759: they went to the shut front door while the rear stood
        // open). Only the player's own door set (#3124, not Omsi.exe's) keeps them off
        // those doors for good.
        let restrict_noticketsale = is_buying && is_player && doors != EntryDoors::AsBus;
        let search_list: Vec<_> = if restrict_noticketsale {
            list.iter()
                .enumerate()
                .map(|(k, pt)| {
                    if flags.get(k).is_some_and(|f| f.0) {
                        None
                    } else {
                        *pt
                    }
                })
                .collect()
        } else {
            list.clone()
        };
        // ... unless that leaves the buyer no door at all (`last` on a bus whose rear door
        // sells no tickets): then they go to an allowed door as anybody else would, instead
        // of never boarding.
        let search_list = if restrict_noticketsale && search_list.iter().all(Option::is_none) {
            list.clone()
        } else {
            search_list
        };
        // Rear door boarding (#4055): the doors past the front one count too, open or shut,
        // so the nearest one wins instead of the queue filing to the front. A door that stays
        // shut while another of the bus is open - a bus whose script never opens it - sends
        // the passenger back to the open doors after half the `DOOR_GIVE_UP` wait, so the
        // option cannot leave anybody standing at a door that will not open.
        let pt = if self.rear_door_boarding {
            let fallback = p
                .door_since
                .is_some_and(|since| self.time - since > DOOR_GIVE_UP * 0.5);
            bn.cabin
                .entry_nearest(here, &search_list, is_buying, &flags, &open, fallback)
        } else {
            bn.cabin
                .omsi_nearest(
                    here,
                    &search_list,
                    is_buying,
                    false,
                    Some(&flags),
                    Some(&open),
                )
                .or_else(|| {
                    bn.cabin
                        .omsi_nearest(here, &search_list, is_buying, false, Some(&flags), None)
                })
        };
        let p = self.pax_mut(i).unwrap();
        if let Some(q) = pt.and_then(|k| bn.cabin.graph.points.get(k)) {
            p.target = q.as_dvec3();
            p.target_bus = true;
        }
        p.door = pt.and_then(|t| list.iter().position(|e| *e == Some(t)));
    }

    /// sub_62a628: along the paths to the place reserved.
    pub fn route_to_place(&mut self, i: usize, bn: &BusNow) {
        let all = bn.cabin.all_points();
        let seat = self
            .pax(i)
            .unwrap()
            .seat
            .and_then(|k| bn.cabin.seats.get(k))
            .map(|s| s.pos);
        let p = self.pax_mut(i).unwrap();
        if let Some(s) = seat {
            p.pt_target = bn.cabin.omsi_nearest(s, &all, false, true, None, None);
        }
        p.st = 5;
        p.smooth = false;
    }

    /// The task part of the tick (sub_62a6a0 from 0x62b984).
    #[allow(clippy::too_many_arguments)]
    pub fn pax_task(
        &mut self,
        i: usize,
        dt: f32,
        world: &dyn World,
        buses: &[BusNow],
        bus_ix: &HashMap<BusId, usize>,
        at_stops: &HashMap<BusId, BusAtStops>,
        player_bus: Option<&PlayerBusView>,
        taken_ticket: &mut bool,
        remove: &mut Vec<usize>,
    ) {
        let p = self.pax(i).unwrap().clone();
        let bn = p.bus.and_then(|b| bus_ix.get(&b).map(|k| &buses[*k]));
        match p.task {
            Task::WaitingForBus => {
                let Some(stop) = p.stop else { return };
                // In cooperative play the host must reclaim alighting connections
                // before any further boarding. Otherwise both simulations can
                // put the same person aboard two different buses after packet loss.
                if self.mirror && self.return_capable && p.transfer_from == Some(BusId::Player)
                    && p.transfer_count > 0 {
                    return;
                }
                let Some(b) = self.bus_for(i, stop, buses, bus_ix) else {
                    if super::debug_pax() && (self.time * 2.0).fract() < (dt as f64 * 2.0) {
                        let s = &self.stops[&stop];
                        let listed: Vec<String> = s
                            .buses
                            .iter()
                            .map(|(id, inbox)| {
                                format!(
                                    "{id:?} box {inbox} shows {:?}",
                                    bus_ix.get(id).and_then(|k| buses[*k].terminus.clone())
                                )
                            })
                            .collect();
                        let termini = p
                            .line
                            .and_then(|k| s.lines.get(k))
                            .map(|l| l.1.iter().cloned().collect::<Vec<_>>());
                        log::info!(
                            "t={:.1} pax {} at stop {stop} for {:?} (line {:?} termini {:?}): no bus; listed {:?}",
                            self.time,
                            self.people[i].label(),
                            p.dest,
                            p.line,
                            termini,
                            listed
                        );
                    }
                    return;
                };
                let (b, why) = b;
                let Some(bn) = bus_ix.get(&b).map(|k| &buses[*k]) else {
                    return;
                };
                // (a bus they gave up on at its shut doors: once it opens one)
                if self.pax(i).unwrap().shunned == Some(b) {
                    if !bn.entry_open.iter().any(|o| *o) {
                        return;
                    }
                    self.pax_mut(i).unwrap().shunned = None;
                }
                // (#2757) with the setting on they hold where they are until the bus stands
                // still with a door open: nobody walks into a bus still rolling in, nor
                // anywhere near it that means crossing in front of it; standing still is
                // enough with the second one (#4331), the doors open as they walk up
                if self.board_when_stopped
                    && (bn.speed.abs() > super::model::BOARD_STOPPED_SPEED
                        || (!self.board_at_standstill && !bn.entry_open.iter().any(|o| *o)))
                {
                    return;
                }
                self.pax_mut(i).unwrap().bus = Some(b);
                // still rolling in, or standing in the stop's box: to the gather point
                if bn.speed.abs() <= 2.0 && !self.in_stop_box(stop, b) && !self.can_walk_to_stopped_bus(i, stop, bn) {
                    return;
                }
                if super::debug_pax() {
                    log::info!(
                        "t={:.1} pax {} at stop {stop} for {:?}: bus {b:?} showing {:?} ({why:?})",
                        self.time,
                        self.people[i].label(),
                        p.dest,
                        bn.terminus
                    );
                }
                self.set_task(i, Task::ToBus, buses, bus_ix, world);
            }
            Task::ToBus => {
                let Some(stop) = p.stop else { return };
                if self.wheelchairs.is_chair(self.people[i].id) {
                    if let Some(bn) = bn.filter(|b| self.in_stop_box(stop, b.id)
                        || self.can_walk_to_stopped_bus(i, stop, b)) {
                        self.begin_wheelchair_boarding(i, bn, world);
                    } else if p.bus.is_none_or(|id| !self.listed_at(stop, id)) {
                        // A second chair may still be queued when a full bus
                        // pulls away. It has no Journey for the controller to clear.
                        if let Some(pax) = self.pax_mut(i) {
                            pax.bus = None;
                            pax.speed = 0.0;
                            pax.target_bus = false;
                            pax.target = pax.pos;
                        }
                        self.set_task(i, Task::WaitingForBus, buses, bus_ix, world);
                    }
                    return;
                }
                if let Some(bn) = bn {
                    if bn.speed.abs() < 3.0 && (self.in_stop_box(stop, bn.id) || self.can_walk_to_stopped_bus(i, stop, bn)) {
                        // A seat in a disconnected trailer needs an entry on this side
                        // too; otherwise a passenger reserves it and can never board.
                        let side = self.preferred_entry_side(stop, bn, p.pos);
                        let off: Vec<bool> = bn
                            .cabin
                            .seats
                            .iter()
                            .enumerate()
                            .map(|(k, seat)| {
                                bn.places_off.get(k).copied().unwrap_or(false)
                                    || !bn.cabin.entries.iter().any(|door| {
                                        door.point.is_some()
                                            && door.group == seat.group
                                            && entry_on_platform(side, door.side)
                                    })
                            })
                            .collect();
                        let short =
                            self.short_rides_stand && short_ride(p.dest.as_deref(), p.ride_km);
                        let place = if short {
                            self.reserve_by_a_door(bn.id, &bn.cabin.seats, &off, &bn.cabin.exits)
                        } else {
                            None
                        };
                        if let Some(k) =
                            place.or_else(|| self.reserve_place(bn.id, &bn.cabin.seats, &off))
                        {
                            let (tk, id) = self.decide_pax_ticket(i, bn);
                            let price = self
                                .tickets
                                .as_ref()
                                .and_then(|t| t.tickets.get(id.saturating_sub(1) as usize))
                                .map(|t| t.value)
                                .unwrap_or(0.0);
                            self.pax_mut(i).unwrap().seat = Some(k);
                            self.new_ticket(
                                i,
                                tk,
                                id,
                                if id > 0 { price } else { 0.0 },
                                bn.id == BusId::Player,
                            );
                            self.set_task(i, Task::WalkingToBus, buses, bus_ix, world);
                        }
                    }
                }
                self.pax_mut(i).unwrap().short = true;
                // the bus is gone from the stop: back to a waiting place
                let gone = match self.pax(i).unwrap().bus {
                    Some(b) => !self.listed_at(stop, b),
                    None => true,
                };
                if gone && self.pax(i).unwrap().task == Task::ToBus {
                    self.set_task(i, Task::WalkingToBusstop, buses, bus_ix, world);
                }
            }
            Task::WalkingToBus => self.task_to_bus(i, buses, bus_ix, world),
            Task::InBusToPlace => {
                self.task_to_place(i, dt, buses, bus_ix, world, player_bus, taken_ticket)
            }
            Task::InBusToExit => self.task_to_exit(i, buses, bus_ix, at_stops, world, remove),
            Task::WalkingToBusstop => {
                if p.st == 3 {
                    self.set_task(i, Task::WaitingForBus, buses, bus_ix, world);
                } else {
                    self.pax_mut(i).unwrap().pax_state = 1.0;
                }
            }
            Task::SittingInBus => {
                // BCS inspectors leave only through the inspection lifecycle, never
                // at the route terminus, a random distance or an all-exit stop.
                if p.inspector { return; }
                let Some(b) = p.inside else { return };
                // (a rider a saved game put aboard: going where the trip's people go, once
                // the player has a duty)
                if p.restored && p.dest.is_none() && b == BusId::Player && self.duty.is_some() {
                    let dest = self.restored_dest(world);
                    let pp = self.pax_mut(i).unwrap();
                    pp.restored = false;
                    pp.dest = dest;
                    return;
                }
                let reg = at_stops.get(&b).cloned().unwrap_or_default();
                let km = self.odometer.get(&b).copied().unwrap_or(0.0);
                if let Some(bn) = bn {
                    if let Some(stop) = bn.next_stop.as_ref().or(reg.request_next.as_ref()) {
                        let force_exit = reg.all_exit
                            && !bn.terminus.as_ref().is_some_and(|name| stop.is_named(name));
                        if !force_exit && p.dest.as_ref().is_some_and(|dest| stop.is_named(dest)) {
                            // (or simply under way: many buses report a door "open" to the
                            // passengers while its release is on, and with that their riders
                            // never chose a point and asked only once the stop was in
                            // reach, a few metres before it, #2346)
                            let departing = (bn.speed.abs() > 0.1
                                && !bn.entry_open.iter().chain(&bn.exit_open).any(|open| *open))
                                || bn.speed.abs() > 3.0;
                            let arrived = reg.next == Some(stop.id)
                                && bn.speed.abs() < 1.0
                                && bn.exit_open.iter().any(|open| *open);
                            if arrived
                                || self
                                    .pax_mut(i)
                                    .unwrap()
                                    .wants_stop_at(stop, bn.pos, departing)
                            {
                                self.set_task(i, Task::InBusToExit, buses, bus_ix, world);
                            }
                            // The boarding range must not override a later random point
                            // on short legs, including those ending at the terminus.
                            return;
                        }
                    }
                }
                if reg.all_exit {
                    self.set_task(i, Task::InBusToExit, buses, bus_ix, world);
                    return;
                }
                if let (Some(next), Some(dest)) = (reg.next, p.dest.as_ref()) {
                    let name = self
                        .stops
                        .get(&next)
                        .map(|s| s.name.trim().to_string())
                        .unwrap_or_default();
                    if self.stops.get(&next).is_some_and(|s| s.is_named(dest)) {
                        self.set_task(i, Task::InBusToExit, buses, bus_ix, world);
                        return;
                    }
                    if p.alt.as_ref().is_some_and(|a| a.trim() == name) && !p.alt_seen {
                        let r = self.rand_f() as f32;
                        let pp = self.pax_mut(i).unwrap();
                        pp.alt_seen = true;
                        pp.km_start = km;
                        pp.ride_km = (pp.alt_m / 1000.0) * (0.2 + 0.6 * r);
                    }
                }
                let p = self.pax(i).unwrap();
                if (p.alt_seen || p.dest.is_none()) && p.km_start + (p.ride_km as f64) < km {
                    self.set_task(i, Task::InBusToExit, buses, bus_ix, world);
                }
            }
            Task::Nothing => {}
        }
    }

    /// Task 3 (sub_62a6a0 case 3): to the door and in.
    pub fn task_to_bus(
        &mut self,
        i: usize,
        buses: &[BusNow],
        bus_ix: &HashMap<BusId, usize>,
        world: &dyn World,
    ) {
        let p = self.pax(i).unwrap().clone();
        let Some(bn) = p.bus.and_then(|b| bus_ix.get(&b).map(|k| &buses[*k])) else {
            self.set_task(i, Task::WalkingToBusstop, buses, bus_ix, world);
            return;
        };
        let door_x = p
            .door
            .and_then(|d| bn.cabin.entries.get(d))
            .map(|e| e.inside.x)
            .unwrap_or(0.0);
        let open = p
            .door
            .map(|d| bn.entry_open.get(d).copied().unwrap_or(false))
            .unwrap_or(false);
        {
            let pp = self.pax_mut(i).unwrap();
            pp.clamp = true;
            pp.clamp_left = door_x < 0.0;
            pp.clamp_x = if pp.clamp_left {
                bn.centre.x - bn.half.x - 0.5
            } else {
                bn.centre.x + bn.half.x + 0.5
            };
            pp.clamp_open = open;
        }
        // a shut door is asked for, from the moment they stand at it
        if p.st == 3 || p.st == 2 {
            if let Some(d) = p.door {
                if let Some((e, _)) = self.pax_req.get_mut(&bn.id) {
                    if let Some(r) = e.get_mut(d) {
                        *r = true;
                    }
                }
            }
        }
        if p.seat.is_none() {
            self.set_task(i, Task::WalkingToBusstop, buses, bus_ix, world);
            return;
        }
        // At a shut door that stays shut - a bus on its layover, at the end of its trip, or
        // standing in the stop's box without serving it - nobody stands pressed against it
        // for good: after `DOOR_GIVE_UP` the place is given back and the person waits at the
        // stop again, for this bus only once it opens a door (they stood at its doors for
        // ten minutes and more).
        // (with rear door boarding the door they stand at is what counts, #4055: one other
        // door being open does not send them away, but their own staying shut for
        // `DOOR_GIVE_UP` takes them back to the open ones - see `choose_entry`)
        let walking_to_open_fallback = p.st == 1
            && open
            && p.door_since
                .is_some_and(|s| self.time - s > DOOR_GIVE_UP * 0.5);
        let at_shut_door =
            p.st == 2 && (!bn.entry_open.iter().any(|o| *o) || (self.rear_door_boarding && !open));
        let (since, give_up) = if walking_to_open_fallback {
            (p.door_since, false)
        } else {
            shut_door_wait(p.door_since, self.time, at_shut_door)
        };
        self.pax_mut(i).unwrap().door_since = since;
        if give_up {
            if let Some(k) = p.seat {
                self.free_seat(bn.id, k);
            }
            let pp = self.pax_mut(i).unwrap();
            pp.seat = None;
            pp.door_since = None;
            pp.shunned = Some(bn.id);
            if super::debug_pax() {
                log::info!(
                    "t={:.1} pax {} gives up at the shut doors of {:?}",
                    self.time,
                    self.people[i].label(),
                    bn.id
                );
            }
            self.set_task(i, Task::WalkingToBusstop, buses, bus_ix, world);
            return;
        }
        let stop = p.stop;
        let in_stop_box = stop.is_some_and(|s| self.in_stop_box(s, bn.id));
        // The approach and reservation stages already admit a correctly aligned,
        // open, same-platform door just outside the map's stop box. Do not revoke
        // that reservation at the final doorway simply because the pole is offset.
        // The fallback still checks the stop ID, vehicle direction and speed,
        // elevation, entry side and distance to a physically open entry.
        let reachable_door = stop.is_some_and(|s| self.can_walk_to_stopped_bus(i, s, bn));
        let ok = bn.speed.abs() < 3.0
            && (in_stop_box || reachable_door)
            && !bn.cabin.graph.points.is_empty();
        if ok {
            if p.st != 3 {
                self.choose_entry(i, buses, bus_ix);
                let open = self
                    .pax(i)
                    .unwrap()
                    .door
                    .map(|d| bn.entry_open.get(d).copied().unwrap_or(false))
                    .unwrap_or(false);
                let pp = self.pax_mut(i).unwrap();
                pp.short = !open;
                pp.st = 1;
                pp.pax_state = 1.0;
                return;
            }
            if self.pax(i).is_some_and(|p| p.door.is_none()) {
                self.choose_entry(i, buses, bus_ix);
                if self.pax(i).is_some_and(|p| p.door.is_none()) {
                    if debug_pax() {
                        log::info!("pax {} not boarding {:?}: no same-side entry point",
                            self.people[i].id, bn.id);
                    }
                    return;
                }
            }
            // in the doorway, but the plugins have not had their say about the ticket yet
            // (`TICKET_HOLD` at most): they could still make it a pass, which decides the
            // way in
            if self.ticket_pending(i) {
                return;
            }
            // in the doorway: the driver is greeted (the player's bus)
            if bn.id == BusId::Player {
                self.greet_or_complain(i, bn);
                if !in_stop_box {
                    log::info!(
                        "PASSENGER_BOARDING_AUDIT outcome=boarded_offset_stop passenger={} stop={:?} bus={:?} entry={:?} speed_mps={:.2}",
                        self.people[i].id, stop, bn.id, self.pax(i).unwrap().door, bn.speed);
                }
            }
            self.set_task(i, Task::InBusToPlace, buses, bus_ix, world);
            return;
        }
        // Emit a single diagnostic when the passenger loses its reservation
        // instead of spamming a message every simulation frame at the doorway.
        if bn.id == BusId::Player && p.st >= 2 {
            let reason = if bn.speed.abs() >= 3.0 { "bus_moving" }
                else if stop.is_none() { "stop_missing" }
                else if bn.cabin.graph.points.is_empty() { "cabin_path_missing" }
                else { "outside_stop_box_and_no_reachable_open_entry" };
            log::info!(
                "PASSENGER_BOARDING_AUDIT outcome=returned_to_stop reason={} passenger={} stop={:?} bus={:?} in_box={} reachable_door={} entry={:?} open={:?} speed_mps={:.2} pos={:?}",
                reason, self.people[i].id, stop, bn.id, in_stop_box, reachable_door,
                p.door, bn.entry_open, bn.speed, self.people[i].position);
        }
        // the bus pulls away again: the place is given back
        if let Some(k) = p.seat {
            self.free_seat(bn.id, k);
        }
        self.pax_mut(i).unwrap().seat = None;
        if bn.speed.abs() >= 3.0 {
            self.set_task(i, Task::ToBus, buses, bus_ix, world);
        } else {
            self.set_task(i, Task::WalkingToBusstop, buses, bus_ix, world);
        }
    }

    /// Task 4 (case 4): the validator, the cash desk, and on to the place.
    #[allow(clippy::too_many_arguments)]
    pub fn task_to_place(
        &mut self,
        i: usize,
        dt: f32,
        buses: &[BusNow],
        bus_ix: &HashMap<BusId, usize>,
        world: &dyn World,
        player_bus: Option<&PlayerBusView>,
        taken_ticket: &mut bool,
    ) {
        let p = self.pax(i).unwrap().clone();
        let Some(bn) = p.inside.and_then(|b| bus_ix.get(&b).map(|k| &buses[*k])) else {
            return;
        };
        if p.st == 7 {
            if p.ticket < TICKET_STAMP {
                self.set_task(i, Task::SittingInBus, buses, bus_ix, world);
                return;
            }
            if bn.id != BusId::Player {
                let pp = self.pax_mut(i).unwrap();
                pp.sub = 0;
                pp.ticket = TICKET_NONE;
            } else {
                let pp = self.pax_mut(i).unwrap();
                pp.st = 9;
                pp.smooth = true;
                if pp.ticket == TICKET_STAMP {
                    if let Some(&(_, dev)) = pp.stamper.and_then(|k| bn.cabin.stampers.get(k)) {
                        pp.target = dev.as_dvec3();
                        pp.target_bus = true;
                        pp.reach_at = dev;
                    }
                    pp.timer = 1.0;
                    pp.reach = true;
                    pp.sub = 1;
                } else {
                    pp.sub = 3;
                    if let Some(m) = bn.cabin.money_point {
                        pp.target = m.as_dvec3();
                        pp.target_bus = true;
                        pp.reach_at = m;
                    }
                }
            }
        }
        let p = self.pax(i).unwrap().clone();
        if p.ticket == TICKET_STAMP {
            if p.sub == 1 && p.timer < 0.5 {
                // the validator stamps
                self.stamped.push((bn.id, p.stamper));
                let pp = self.pax_mut(i).unwrap();
                pp.sub = 2;
                pp.reach = false;
            } else if p.sub == 2 && p.timer <= 0.0 {
                self.route_to_place(i, bn);
                let pp = self.pax_mut(i).unwrap();
                pp.pt = pp
                    .stamper
                    .and_then(|k| bn.cabin.stampers.get(k))
                    .and_then(|s| s.0);
                pp.ticket = TICKET_NONE;
                pp.sub = 0;
            }
        } else if p.ticket == TICKET_BUY {
            self.desk_sale(i, dt, bn, player_bus, taken_ticket);
        }
    }

    /// Task 5 (case 5): to the exit, out.
    pub fn task_to_exit(
        &mut self,
        i: usize,
        buses: &[BusNow],
        bus_ix: &HashMap<BusId, usize>,
        at_stops: &HashMap<BusId, BusAtStops>,
        world: &dyn World,
        remove: &mut Vec<usize>,
    ) {
        let p = self.pax(i).unwrap().clone();
        let Some(b) = p.inside else { return };
        let Some(bn) = bus_ix.get(&b).map(|k| &buses[*k]) else {
            return;
        };
        let reg = at_stops.get(&b).cloned().unwrap_or_default();
        if bn.speed.abs() >= 1.0 {
            self.pax_mut(i).unwrap().timer = 1.0;
        }
        let door_open = p
            .door
            .map(|d| bn.exit_open.get(d).copied().unwrap_or(false))
            .unwrap_or(false);
        let may_leave = door_open && (reg.next.is_some() || p.complaint == 3);
        if bn.id == BusId::Player && bn.speed.abs() < 1.0
            && p.door_since.is_some_and(|since| self.time - since >= 8.0)
            && (!may_leave || p.st != 7) {
            let reason = if reg.next.is_none() && p.complaint != 3 {
                "stop_not_recognized"
            } else if p.door.is_none() { "no_exit_selected" }
              else if !door_open { "selected_exit_closed" }
              else { "walking_or_path_blocked" };
            log::info!(
                "passenger exit blocked: id={} reason={} st={} door={:?} next={:?} served={:?} destination={:?} pt={:?} target={:?} entry_open={:?} exit_open={:?}",
                self.people[i].id, reason, p.st, p.door, reg.next, bn.served,
                p.dest, p.pt, p.pt_target, bn.entry_open, bn.exit_open);
            let now = self.time;
            self.pax_mut(i).unwrap().door_since = Some(now);
        }
        self.pax_mut(i).unwrap().short = !may_leave;
        let at_exit_threshold = p.door.and_then(|door| bn.cabin.exits.get(door))
            .is_some_and(|door| (p.pos - door.inside.as_dvec3()).length() <= 0.45);
        let out = (p.st == 7 || at_exit_threshold) && bn.speed.abs() < 1.0 && may_leave;
        if out && bn.id==BusId::Player {self.thank_on_exit(i);}
        if !out {
            if reg.next.is_none() {
                if bn.id == BusId::Player {
                    self.stop_request = true;
                }
                return;
            }
            if p.timer <= 0.0 {
                // the bus stands: the nearest exit that is open now (0x62d6b1 passes the
                // exits' open states, +0x6e0: a shut door is skipped, none open gives the
                // first). Without them the nearest door was taken again, open or shut, and
                // people walked on to a shut front door with the others open (#493).
                // Once a second: with the timer left run out, the way was found afresh every
                // frame from the nearest point, and whoever had left a point was pulled back
                // to it - the people coming down from the upper deck never got off the stairs.
                self.pax_mut(i).unwrap().timer = 1.0;
                let all = bn.cabin.all_points();
                let pp = self.pax_mut(i).unwrap();
                let here = pp.pos.as_vec3();
                // (the exits of the sections they are in)
                let group = bn.cabin.group_at(
                    pp.pt
                        .or_else(|| bn.cabin.omsi_nearest(here, &all, false, false, None, None)),
                );
                let exits = bn.cabin.in_group(bn.cabin.exit_points(), group);
                let open: Vec<bool> = (0..exits.len())
                    .map(|k| bn.exit_open.get(k).copied().unwrap_or(false))
                    .collect();
                // (with every exit still shut - the bus rolling in - the nearest exit, not the
                // first of the list: the people of the whole saloon gathered at one door while
                // the others stood empty, #1149)
                let any_open = open.iter().zip(&exits).any(|(o, e)| *o && e.is_some());
                let target = bn.cabin.omsi_nearest(
                    here,
                    &exits,
                    false,
                    false,
                    None,
                    any_open.then_some(open.as_slice()),
                );
                if pp.st == 5 {
                    // walking: on from the point walked to, towards the new door (Omsi.exe
                    // changes only the target and the door)
                    pp.pt_target = target;
                } else if target != pp.pt_target || pp.st != 7 {
                    pp.pt = bn.cabin.omsi_nearest(here, &all, false, false, None, None);
                    pp.pt_target = target;
                    pp.st = 5;
                }
                pp.door = pp
                    .pt_target
                    .and_then(|t| exits.iter().position(|e| *e == Some(t)));
            }
            if bn.id == BusId::Player {
                self.stop_request = true;
            }
            if let Some(d) = self.pax(i).unwrap().door {
                if let Some((_, x)) = self.pax_req.get_mut(&b) {
                    if let Some(r) = x.get_mut(d) {
                        *r = true;
                    }
                }
            }
            return;
        }
        // out of the bus: into the world, on along the pavement (task 8) - or, with no
        // pavement there, a few steps away from the door (`away_point`)
        let Some((w, h)) = self.pax_world(&p, buses, bus_ix) else {
            return;
        };
        // (facing away from the bus's side: they stepped out walking along the aisle, and
        // with no pavement in reach they stood there with their back or their side to the
        // door, #1290)
        let h = p
            .inside
            .and_then(|b| bus_ix.get(&b))
            .map(|k| &buses[*k])
            .map_or(h, |bn| away_from_side(bn.pos, bn.fwd(), w, h));
        let away = {
            let l = p.pos.as_vec3();
            let side = p
                .door
                .and_then(|d| bn.cabin.exits.get(d))
                .map(|e| e.side)
                .unwrap_or(1.0);
            let out = (bn.world(l + Vec3::X * side) - bn.world(l)).normalize_or_zero();
            let along = (bn.world(l + Vec3::Y) - bn.world(l)).normalize_or_zero();
            away_point(w, out, along, self.people[i].id)
        };
        let stop = reg.next;
        let pp = self.pax_mut(i).unwrap();
        pp.inside = None;
        pp.pos = w;
        pp.yaw = h.to_radians();
        if debug_pax() {
            log::info!(
                "t={:.1} pax {} gets off at stop {:?} by exit {:?}",
                self.time,
                self.people[i].label(),
                stop,
                p.door
            );
        }
        if self.try_connection(i, w, h, stop, bn.id, buses, bus_ix, world) {
            return;
        }
        self.walk_street_from_bus(i, w, h, stop, away, world, remove);
    }

    /// Reuse this person and its network id instead of spawning a second passenger.
    pub(super) fn try_connection(&mut self, i: usize, at: DVec3, heading: f64, from_stop: Option<i64>, from_bus: BusId,
        buses: &[BusNow], bus_ix: &HashMap<BusId, usize>, world: &dyn World) -> bool {
        if self.people[i].remote || (self.mirror && !self.return_capable) { return false; }
        let percent = self.transfer_percent;
        if percent <= 0.0 || !percent.is_finite() || from_stop.is_none() {
            return false;
        }
        let count = self.pax(i).map_or(0, |p| p.transfer_count);
        if count >= 2 {
            return false;
        }
        if self.rand_f() * 100.0 >= percent.clamp(0.0, 100.0) as f64 {
            if from_bus == BusId::Player {
                log::debug!("Passenger connection: chance_percent={percent:.0} outcome=not_drawn");
            }
            return false;
        }
        let mut candidates: Vec<_> =
            self.stops
                .iter()
                .filter_map(|(id, s)| {
                    if (s.pos.z - at.z).abs() > 2.0 || (s.pos - at).length_squared() > 80.0 * 80.0 {
                        return None;
                    }
                    // Check cheaper service availability before sampling up to 40 ground
                    // positions and tracing a collision ray at a busy interchange.
                    let serves = |bn: &BusNow, dest: &str, terms: &HashSet<String>| {
                        !matches!(bn.takes, Takes::Nobody)
                            && !bn.route.as_ref().is_some_and(|r| r.is_last_stop(s))
                            && bn.terminus.as_deref().is_some_and(|term| {
                                fit(*id, s, Some(dest), terms, term, &bn.takes)
                                    .or_else(|| {
                                        bn.route.as_ref().and_then(|r| r.takes_waiting_for(terms))
                                    })
                                    .is_some()
                            })
                    };
                    let mut choices = Vec::new();
                    for (dest, weight) in &s.dests {
                        if !weight.is_finite() || *weight <= 0. || s.is_named(dest) {
                            continue;
                        }
                        let Some(line) = s.lines.iter().position(|(name, terms)| {
                            name.trim() == dest.trim() && !terms.is_empty()
                        }) else {
                            continue;
                        };
                        let terms = &s.lines[line].1;
                        let ready = s.buses.iter().any(|(b, in_box)| {
                            *b != from_bus
                                && *in_box
                                && bus_ix.get(b).is_some_and(|k| {
                                    let bn = &buses[*k];
                                    bn.speed.abs() < 1.
                                        && bn.entry_open.iter().any(|o| *o)
                                        && serves(bn, dest, terms)
                                })
                        });
                        // A connection can wait at the very same pole for ANOTHER service.
                        // At a route's terminus it must not queue for the bus just left.
                        if Some(*id) == from_stop && !ready {
                            let other_service = bus_ix.get(&from_bus).is_some_and(|k| {
                                let origin = &buses[*k];
                                !origin
                                    .terminus
                                    .as_deref()
                                    .is_some_and(|t| terms.contains(t.trim()))
                                    && !origin
                                        .route
                                        .as_ref()
                                        .is_some_and(|r| r.takes_waiting_for(terms).is_some())
                            });
                            if !other_service {
                                continue;
                            }
                        }
                        if !ready
                            && !self.due_dests.as_ref().is_some_and(|d| {
                                d.get(id).is_some_and(|set| set.contains(dest.trim()))
                            })
                        {
                            continue;
                        }
                        choices.push((dest.clone(), line, f64::from(*weight), ready));
                    }
                    if choices.is_empty() {
                        return None;
                    }
                    if !connection_walkable(at, s.gather, |x, y, z| world.walk_height_near(x, y, z))
                    {
                        return None;
                    }
                    if world.collision().ray_blocked(
                        at + DVec3::Z * 0.9,
                        s.gather + DVec3::Z * 0.9,
                        0.1,
                        0.6,
                    ) {
                        return None;
                    }
                    let ready = choices.iter().any(|c| c.3);
                    if ready {
                        choices.retain(|c| c.3);
                    }
                    Some((*id, ready, (s.pos - at).length_squared(), choices))
                })
                .collect();
        candidates.sort_by(|a, b| {
            b.1.cmp(&a.1)
                .then_with(|| a.2.total_cmp(&b.2))
                .then_with(|| a.0.cmp(&b.0))
        });
        if let Some((stop, ready, _, choices)) = candidates.into_iter().next() {
            // The percentage was already drawn. Unlike ordinary street spawning,
            // selecting an onward destination must not draw "no bus journey" again
            // when this map's destination weights add up to less than one.
            let total: f64 = choices.iter().map(|c| c.2).sum();
            let mut roll = self.rand_f() * total;
            let mut selected = &choices[choices.len() - 1];
            for choice in &choices {
                roll -= choice.2;
                if roll < 0. {
                    selected = choice;
                    break;
                }
            }
            let (dest, line, _, _) = selected;
            let walk = self.pax(i).map_or(1.1, |p| p.walk_speed);
            let mut next = Pax::new(walk, self.rand_f());
            next.stop = Some(stop);
            next.dest = Some(dest.clone());
            next.line = Some(*line);
            next.pos = at;
            next.yaw = heading.to_radians();
            next.transfer_from = Some(from_bus);
            next.transfer_count = count + 1;
            let p = &mut self.people[i];
            p.position = at;
            p.heading = heading;
            p.place = Place::Ground;
            p.interior = 0.0;
            p.vel = DVec2::ZERO;
            p.t_state = 0.0;
            p.state = State::Pax(Box::new(next));
            self.set_task(i, Task::WalkingToBusstop, buses, bus_ix, world);
            if from_bus == BusId::Player {
                log::debug!(
                    "Passenger connection: chance_percent={percent:.0} outcome=walking from_stop={from_stop:?} to_stop={stop} destination={dest:?} bus_ready={ready}"
                );
            }
            return true;
        }
        if from_bus == BusId::Player {
            log::debug!(
                "Passenger connection: chance_percent={percent:.0} outcome=no_reachable_onward_service from_stop={from_stop:?}"
            );
        }
        false
    }

    /// `walk_street` for somebody off a bus: where the stop has no pavement to go on
    /// along, they walk to `away` first (`State::Leaving`) instead of standing in the door.
    #[allow(clippy::too_many_arguments)]
    pub fn walk_street_from_bus(
        &mut self,
        i: usize,
        at: DVec3,
        heading: f64,
        stop: Option<i64>,
        away: DVec3,
        world: &dyn World,
        remove: &mut Vec<usize>,
    ) {
        self.walk_street(i, at, heading, stop, world, remove);
        if matches!(self.people[i].state, State::Standing) {
            self.people[i].state = State::Leaving { to: away };
        }
    }

    /// sub_626818 / task 8: on as a pedestrian along the pavement from the stop - or gone
    /// when there is none.
    pub fn walk_street(
        &mut self,
        i: usize,
        at: DVec3,
        heading: f64,
        stop: Option<i64>,
        world: &dyn World,
        remove: &mut Vec<usize>,
    ) {
        let _ = world;
        self.walk_street_plain(i, at, heading, stop, remove)
    }

    pub fn walk_street_plain(
        &mut self,
        i: usize,
        at: DVec3,
        heading: f64,
        stop: Option<i64>,
        remove: &mut Vec<usize>,
    ) {
        let lane = stop.and_then(|s| self.stops.get(&s)).and_then(|s| s.lane);
        let p = &mut self.people[i];
        p.position = at;
        p.heading = heading;
        p.place = Place::Ground;
        p.interior = 0.0;
        p.vel = DVec2::ZERO;
        p.t_state = 0.0;
        let _ = &remove;
        match (lane, self.ped.as_ref()) {
            (Some((l, s)), Some(_)) => {
                let leg = Leg {
                    lane: l,
                    a: s,
                    b: s,
                };
                p.state = State::Strolling(PedWalk::new(vec![leg], true, 0.0));
            }
            _ => p.state = State::Standing,
        }
    }
}

/// The heading (degrees, 0 along +y) of somebody stepping out at `at` of a bus standing at
/// `bus` with its front along `fwd`: straight away from the side of the bus they are on.
/// `h` when they are not beside it (on its axis).
pub fn away_from_side(bus: DVec3, fwd: DVec2, at: DVec3, h: f64) -> f64 {
    let d = (at - bus).truncate();
    let side = d - fwd * d.dot(fwd);
    if side.length() < 0.1 {
        return h;
    }
    side.x.atan2(side.y).to_degrees().rem_euclid(360.0)
}

#[cfg(test)]
mod away_tests {
    use super::*;

    #[test]
    fn people_getting_off_face_away_from_the_bus() {
        // a bus heading north (+y): its right-hand doors open to the east
        let h = away_from_side(
            DVec3::ZERO,
            DVec2::new(0.0, 1.0),
            DVec3::new(1.4, 3.0, 0.0),
            0.0,
        );
        assert!((h - 90.0).abs() < 1e-6, "{h}");
        // heading east (+x), doors on the right open to the south
        let h = away_from_side(
            DVec3::new(10.0, 10.0, 0.0),
            DVec2::new(1.0, 0.0),
            DVec3::new(7.0, 8.6, 0.0),
            0.0,
        );
        assert!((h - 180.0).abs() < 1e-6, "{h}");
        // left-hand doors (driving on the left): to the west of a bus heading north
        let h = away_from_side(
            DVec3::ZERO,
            DVec2::new(0.0, 1.0),
            DVec3::new(-1.4, -2.0, 0.0),
            0.0,
        );
        assert!((h - 270.0).abs() < 1e-6, "{h}");
    }
}

/// Where somebody off a bus walks to where no pavement is: 2.5 to 5 m out from the door
/// (`out`: away from the bus's side, unit) and up to 7 m to either side along the bus
/// (`along`, unit), by the person's number, so that a busload spreads out instead of
/// crowding the doorway.
pub fn away_point(door: DVec3, out: DVec3, along: DVec3, id: u32) -> DVec3 {
    let r = |k: u32| {
        (id.wrapping_mul(2_654_435_761)
            .wrapping_add(k.wrapping_mul(40_503))
            % 1000) as f64
            / 1000.0
    };
    door + out * (2.5 + 2.5 * r(1)) + along * (14.0 * r(2) - 7.0)
}

#[cfg(test)]
mod connection_tests {
    use super::*;
    #[test]
    fn bcs_inspector_does_not_request_a_stop_or_leave_at_terminus() {
        let (root, mut h, world, i) = fixture("inspector-no-exit");
        let buses = vec![bus(&root, BusId::Player, "Destino", DVec3::new(40., 0., 0.))];
        let ix = HashMap::from([(BusId::Player, 0)]);
        let regs = HashMap::from([(BusId::Player, BusAtStops { all_exit: true, ..Default::default() })]);
        let p = h.pax_mut(i).unwrap();
        p.inspector = true;
        p.inside = Some(BusId::Player);
        p.bus = Some(BusId::Player);
        p.task = Task::SittingInBus;
        p.seat = Some(0);
        p.pax_state = 2.0;
        h.people[i].place = Place::Bus(BusId::Player, Vec3::ZERO);
        h.set_task(i, Task::InBusToExit, &buses, &ix, &world);
        assert_eq!(h.pax(i).unwrap().task, Task::SittingInBus);
        assert_eq!(h.pax(i).unwrap().seat, Some(0));
        assert!(!h.stop_request);
        let mut ticket = false;
        let mut removed = Vec::new();
        h.pax_tick(i, 0.1, &world, &buses, &ix, &regs, None, &mut ticket, &mut removed);
        assert_eq!(h.pax(i).unwrap().task, Task::SittingInBus);
        assert_eq!(h.pax(i).unwrap().seat, Some(0));
        assert!(!h.stop_request);
        assert!(removed.is_empty());
        std::fs::remove_dir_all(root).unwrap();
    }
    #[test]
    fn medical_patient_keeps_the_seat_at_an_alighting_stop_and_releases_on_cancel() {
        let (root,mut h,world,i)=fixture("medical-seat-hold");
        let buses=vec![bus(&root,BusId::Player,"Destino",DVec3::new(40.,0.,0.))];
        let ix=HashMap::from([(BusId::Player,0)]);
        let regs=HashMap::from([(BusId::Player,BusAtStops{all_exit:true,..Default::default()})]);
        let p=h.pax_mut(i).unwrap();p.inside=Some(BusId::Player);p.bus=Some(BusId::Player);
        p.task=Task::SittingInBus;p.seat=Some(0);p.st=0;p.pos=DVec3::new(0.,1.,0.);p.pax_state=2.0;
        h.people[i].place=Place::Bus(BusId::Player,Vec3::new(0.,1.,0.));
        assert_eq!(h.people[i].activity,Activity::Stand,"reproduce the stale walker activity of a seated passenger");
        let id=h.people[i].id;h.hold_for_responder(Some(id));
        assert!(h.pax(i).unwrap().responder_hold);
        let mut ticket=false;let mut remove=Vec::new();
        h.pax_tick(i,0.1,&world,&buses,&ix,&regs,None,&mut ticket,&mut remove);
        assert_eq!(h.pax(i).unwrap().task,Task::SittingInBus);
        assert_eq!(h.pax(i).unwrap().seat,Some(0));
        assert!(h.people[i].position.x>39.,"patient must still follow the bus world transform");
        assert!(remove.is_empty());
        h.hold_for_responder(None);
        h.pax_tick(i,0.1,&world,&buses,&ix,&regs,None,&mut ticket,&mut remove);
        assert_eq!(h.pax(i).unwrap().task,Task::InBusToExit);
        std::fs::remove_dir_all(root).unwrap();
    }
    #[test]
    fn medical_patient_eligibility_reads_the_seat_state_not_the_walker_cache() {
        let (root,mut h,_world,i)=fixture("medical-seat-eligibility");
        let p=h.pax_mut(i).unwrap();
        p.inside=Some(BusId::Player);p.bus=Some(BusId::Player);
        p.task=Task::SittingInBus;p.seat=Some(0);p.pax_state=2.0;
        h.people[i].place=Place::Bus(BusId::Player,Vec3::ZERO);
        assert_eq!(h.people[i].activity,Activity::Stand);
        assert!(h.people[i].is_local_seated_passenger(BusId::Player));
        h.people[i].activity=Activity::Walk;
        assert!(h.people[i].is_local_seated_passenger(BusId::Player));
        h.pax_mut(i).unwrap().pax_state=0.0;
        assert!(!h.people[i].is_local_seated_passenger(BusId::Player),"standing riders are excluded");
        h.pax_mut(i).unwrap().pax_state=2.0;
        h.people[i].remote=true;
        assert!(!h.people[i].is_local_seated_passenger(BusId::Player),"remote mirrors are excluded");
        h.people[i].remote=false;
        h.pax_mut(i).unwrap().seat=None;
        assert!(!h.people[i].is_local_seated_passenger(BusId::Player),"an assigned seat is required");
        h.pax_mut(i).unwrap().seat=Some(0);
        h.pax_mut(i).unwrap().task=Task::InBusToExit;
        assert!(!h.people[i].is_local_seated_passenger(BusId::Player),"alighting riders are excluded");
        h.pax_mut(i).unwrap().task=Task::SittingInBus;
        h.people[i].place=Place::Ground;
        assert!(!h.people[i].is_local_seated_passenger(BusId::Player),"outside people are excluded");
        std::fs::remove_dir_all(root).unwrap();
    }
    #[test]
    fn medical_patient_test_riders_wait_seated_before_the_incident() {
        let (root,mut h,world,i)=fixture("medical-test-wait");
        let buses=vec![bus(&root,BusId::Player,"Destino",DVec3::new(40.,0.,0.))];
        let ix=HashMap::from([(BusId::Player,0)]);
        let regs=HashMap::from([(BusId::Player,BusAtStops{all_exit:true,..Default::default()})]);
        let p=h.pax_mut(i).unwrap();p.inside=Some(BusId::Player);p.bus=Some(BusId::Player);
        p.task=Task::SittingInBus;p.seat=Some(0);p.st=0;p.pos=DVec3::new(0.,1.,0.);p.pax_state=2.0;
        h.people[i].place=Place::Bus(BusId::Player,Vec3::new(0.,1.,0.));
        h.hold_seated_test_passengers();
        let mut ticket=false;let mut remove=Vec::new();
        h.pax_tick(i,0.1,&world,&buses,&ix,&regs,None,&mut ticket,&mut remove);
        assert_eq!(h.pax(i).unwrap().task,Task::SittingInBus);
        assert!(h.people[i].is_local_seated_passenger(BusId::Player));
        h.hold_for_responder(None);
        h.pax_tick(i,0.1,&world,&buses,&ix,&regs,None,&mut ticket,&mut remove);
        assert_eq!(h.pax(i).unwrap().task,Task::InBusToExit,"normal alighting resumes when the test hold is released");
        std::fs::remove_dir_all(root).unwrap();
    }
    fn fixture(name:&str)->(std::path::PathBuf,PeopleSim,super::upstream_connection_tests::FlatWorld,usize) {
        let root=std::env::temp_dir().join(format!("connection-{name}-{}",std::process::id()));
        let dir=root.join("Humans/Test");std::fs::create_dir_all(&dir).unwrap();
        std::fs::write(dir.join("person.hum"),"[model]\nmodel.cfg\n").unwrap();
        std::fs::write(dir.join("model.cfg"),"").unwrap();
        let mut h=PeopleSim::new(&root,20);h.map_humans_done=true;h.transfer_percent=100.;
        let world=super::upstream_connection_tests::FlatWorld::default();
        h.due_dests=Some(HashMap::from([(1,HashSet::from(["Cidade".into()])),(2,HashSet::from(["Cidade".into()]))]).into());
        let i=h.spawn(&world,DVec3::ZERO,0.,State::Pax(Box::new(Pax::new(1.1,0.5)))).unwrap();
        (root,h,world,i)
    }
    fn bus(root:&Path,id:BusId,terminus:&str,pos:DVec3)->BusNow {
        std::fs::write(root.join("test.bus"),"[boundingbox]\n2.5\n12\n3\n0\n0\n1.5\n[passengercabin]\ncabin.cfg\n[paths]\npaths.cfg\n").unwrap();
        std::fs::write(root.join("paths.cfg"),"[pathpnt]\n1.1\n0\n0.4\n[pathpnt]\n0\n0\n0.5\n[pathlink]\n0\n1\n").unwrap();
        std::fs::write(root.join("cabin.cfg"),"[entry]\n0\n[exit]\n0\n[passpos]\n-0.5\n0\n0.9\n0.45\n0\n").unwrap();
        let def=omsi_vehicle::Vehicle::load(&root.join("test.bus")).unwrap();
        let cabin=Arc::new(Cabin::load_train(&[(&def,Vec3::ZERO,f32::INFINITY, false)]).unwrap());
        BusNow { id,cabin,pos,rot:Mat4::IDENTITY,heading:0.,speed:0.,entry_open:vec![true],exit_open:vec![true],walk_open:None,
            interior:0.,air:CabinAir::default(),half:DVec2::new(1.25,6.),centre:DVec2::ZERO,accel:DVec2::ZERO,
            trailers:vec![],terminus:Some(terminus.into()),takes:Takes::Terminus,next_stop:None,places_off:vec![],served:None,route:None }
    }
    fn stop(at: DVec3) -> PaxStop {
        PaxStop { name:"Platform".into(),alias:String::new(),pos:at,heading:0.,side:0,gather:at,
            spots:vec![],taken:vec![],enter_max:1.,enter_min:0.,length:30.,lane:None,
            was_near:false,near:true,clock_ms:0.,want:0,factor:1.,buses:vec![],
            dests:vec![("Cidade".into(),1.)],lines:vec![("Cidade".into(),HashSet::from(["Destino".into()]))] }
    }
    #[test]
    fn nl_ng_clear_occupied_standing_area_without_changing_destination() {
        use crate::people::wheelchair::{Journey,Profile,Stage};
        let (root,mut h,world,i)=fixture("nl-ng-yield");
        let mut bn=bus(&root,BusId::Player,"Destino",DVec3::ZERO);
        let mut profile:Profile=serde_json::from_str(include_str!("../../../../accessibility-profiles/torino2007.json")).unwrap();
        profile.bay=Vec3::new(-0.63,-0.12,0.506);
        profile.threshold=Vec3::new(1.236,-0.38,0.52);
        profile.route=vec![Vec3::new(0.303,-0.25,0.513)];
        profile.fold=None;
        let file=std::env::var_os("BRIDGE_MAN_BUS").map(std::path::PathBuf::from).unwrap_or_else(|| {
            let mut data=String::from("[entry]\n0\n[exit]\n0\n");
            for x in [-0.6, -0.2, 0.2] {
                for y in [-0.4,0.05] {
                    data+=&format!("[passpos]\n{x}\n{y}\n0.51\n0\n0\n");
                }
            }
            for y in [1.3,1.9,2.5] {
                for x in [-0.8,0.8] {
                    data+=&format!("[passpos]\n{x}\n{y}\n0.95\n0.44\n0\n");
                }
            }
            std::fs::write(root.join("cabin.cfg"),data).unwrap();
            root.join("test.bus")
        });
        let def=omsi_vehicle::Vehicle::load(&file).unwrap();
        bn.cabin=Arc::new(Cabin::load_train(&[(&def,Vec3::ZERO,f32::INFINITY, false)]).unwrap());
        let id=h.people[i].id;
        let mut journey=Journey::new(&profile,0.0,270.0);
        journey.stage=Stage::ToBay;
        journey.local=profile.threshold;
        let mut taken=vec![false;bn.cabin.seats.len()];
        for (k,s) in bn.cabin.seats.iter().enumerate().filter(|(_,s)| !s.seated) {
            let at=s.floor;
            let j=h.spawn(&world,bn.world(at),0.,State::Pax(Box::new(Pax::new(1.1,0.5)))).unwrap();
            let p=h.pax_mut(j).unwrap();
            p.inside=Some(BusId::Player);p.bus=Some(BusId::Player);
            p.task=Task::SittingInBus;p.seat=Some(k);p.st=0;p.pos=at.as_dvec3();
            h.people[j].position=bn.world(at);
            h.people[j].place=Place::Bus(BusId::Player,at);
            taken[k]=true;
        }
        assert_eq!(h.people.len(),7);
        if std::env::var_os("BRIDGE_MAN_FULL").is_some(){taken.fill(true);}
        h.seats.insert(BusId::Player,taken);
        for _ in 0..150 {h.clear_wheelchair_corridor(id,&profile,&journey,&bn,&world,0.05);}
        let mut positions:Vec<Vec3>=Vec::new();
        for p in h.people.iter().filter(|p|p.id!=id){
            let at=bn.to_local(p.position);
            assert!((at-profile.bay).truncate().length()>=0.58,"occupied bay at {at:?}");
            assert!(at.y.abs()>0.65 || at.x < -0.85,"blocked aisle at {at:?}");
            assert!(positions.iter().all(|q|(*q-at).truncate().length()>0.35));
            positions.push(at);
        }
        assert_eq!(positions.len(),6);
        assert_eq!(bn.terminus.as_deref(),Some("Destino"));
        std::fs::remove_dir_all(root).unwrap();
    }
    #[test]
    fn wheelchair_queued_at_a_departed_bus_can_wait_for_the_next_one() {
        let (root, mut sim, world, i) = fixture("wheelchair-departed");
        sim.register_wheelchair(i);
        sim.stops.insert(17, stop(DVec3::ZERO));
        let id = sim.people[i].id;
        let pax = sim.pax_mut(i).unwrap();
        pax.task = Task::ToBus;
        pax.bus = Some(BusId::Player);
        pax.stop = Some(17);
        sim.pax_task(i, 0.05, &world, &[], &HashMap::new(), &HashMap::new(),
            None, &mut false, &mut Vec::new());
        assert_eq!(sim.pax(i).unwrap().task, Task::WaitingForBus);
        assert!(sim.pax(i).unwrap().bus.is_none());
        assert_eq!(sim.people[i].id, id);
        assert!(sim.wheelchairs.is_chair(id));
        std::fs::remove_dir_all(root).unwrap();
    }
    #[test]
    fn wheelchair_boarding_starts_a_new_ride_and_alighting_keeps_the_person() {
        use crate::people::wheelchair::{Journey,Profile,Stage};
        let (root,mut h,world,i)=fixture("wheelchair-ride-history");
        h.transfer_percent=0.0;
        let bn=bus(&root,BusId::Player,"Destino",DVec3::ZERO);
        let profile:Profile=serde_json::from_str(include_str!("../../../../accessibility-profiles/torino2007.json")).unwrap();
        let id=h.people[i].id;
        h.register_wheelchair(i);
        h.odometer.insert(BusId::Player,42.0);
        let mut journey=Journey::new(&profile,0.0,270.0);
        journey.stage=Stage::Riding;journey.boarded=true;journey.local=profile.bay;
        h.wheelchairs.profile=Some(profile.clone());h.wheelchairs.person=Some(id);h.wheelchairs.journey=Some(journey);
        h.finish_wheelchair_service(i,&bn,&[bn.clone()],&world);
        assert_eq!(h.pax(i).unwrap().km_start,42.0,"past bus mileage must not make a new rider immediately want to alight");
        assert_eq!(h.people[i].id,id);
        assert!(h.wheelchairs.is_chair(id));
        assert!(h.wheelchairs.riders.contains_key(&id));
        let mut rider=h.wheelchairs.riders.remove(&id).unwrap();
        rider.journey.stage=Stage::Finished;rider.journey.boarded=false;
        rider.journey.local=profile.outside(0.0);
        h.people[i].position=profile.outside(0.0).as_dvec3();
        h.wheelchairs.person=Some(id);h.wheelchairs.journey=Some(rider.journey);
        h.finish_wheelchair_service(i,&bn,&[bn.clone()],&world);
        assert_eq!(h.people.len(),1);
        assert_eq!(h.people[i].id,id);
        assert!(h.wheelchairs.is_chair(id));
        assert!(matches!(h.people[i].state,State::Leaving{..}|State::Strolling(_)));
        std::fs::remove_dir_all(root).unwrap();
    }
    #[test]
    fn connections_reuse_person_avoid_a_lone_terminus_and_obey_zero() {
        let root=std::env::temp_dir().join(format!("connection-{}",std::process::id()));
        let dir=root.join("Humans/Test");std::fs::create_dir_all(&dir).unwrap();
        std::fs::write(dir.join("person.hum"),"[model]\nmodel.cfg\n").unwrap();
        std::fs::write(dir.join("model.cfg"),"").unwrap();
        let mut h=PeopleSim::new(&root,20);
        h.map_humans_done=true;
        assert!(!h.types.is_empty());
        let world=super::upstream_connection_tests::FlatWorld::default();
        h.due_dests=Some(HashMap::from([(1,HashSet::from(["Cidade".into()])),(2,HashSet::from(["Cidade".into()]))]).into());
        let i=h.spawn(&world,DVec3::ZERO,0.,State::Pax(Box::new(Pax::new(1.1,0.5)))).unwrap();
        h.stops.insert(1,stop(DVec3::ZERO));h.stops.insert(2,stop(DVec3::X*10.));
        let id=h.people[i].id;let n=h.people.len();let ix=HashMap::new();
        h.transfer_percent=0.;
        assert!(!h.try_connection(i,DVec3::ZERO,0.,Some(1),BusId::Player,&[],&ix,&world));
        h.transfer_percent=100.;
        assert!(h.try_connection(i,DVec3::ZERO,0.,Some(1),BusId::Player,&[],&ix,&world));
        let p=h.pax(i).unwrap();assert_eq!(p.stop,Some(2));assert_eq!(p.transfer_from,Some(BusId::Player));
        assert_eq!(p.task,Task::WalkingToBusstop);assert_eq!(p.inside,None);assert_eq!(p.transfer_count,1);
        assert_eq!(h.people[i].id,id);assert_eq!(h.people.len(),n);
        h.stops.remove(&1);h.stops.remove(&2);h.stops.insert(1,stop(DVec3::ZERO));
        assert!(!h.try_connection(i,DVec3::ZERO,0.,Some(1),BusId::Player,&[],&ix,&world));
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn connection_percentage_is_not_multiplied_by_the_maps_unassigned_destination_weight() {
        let (root,mut h,world,i)=fixture("weights");
        let mut next=stop(DVec3::X*10.);next.dests[0].1=0.001;
        h.stops.insert(2,next);
        for _ in 0..100 {
            *h.pax_mut(i).unwrap()=Pax::new(1.1,0.5);
            assert!(h.try_connection(i,DVec3::ZERO,0.,Some(1),BusId::Player,&[],&HashMap::new(),&world));
            assert_eq!(h.pax(i).unwrap().dest.as_deref(),Some("Cidade"));
        }
        h.pax_mut(i).unwrap().transfer_count=2;
        assert!(!h.try_connection(i,DVec3::ZERO,0.,Some(1),BusId::Player,&[],&HashMap::new(),&world));
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn same_pole_accepts_another_service_but_not_the_original_bus() {
        let (root,mut h,world,i)=fixture("same-pole");
        let origin=bus(&root,BusId::Player,"Origem",DVec3::ZERO);
        let mut s=stop(DVec3::ZERO);
        s.dests.insert(0,("Bairro original".into(),1.));
        s.lines.insert(0,("Bairro original".into(),HashSet::from(["Origem".into()])));
        s.buses.push((BusId::Player,true));h.stops.insert(1,s);
        let mut buses=vec![origin];let mut ix=HashMap::from([(BusId::Player,0)]);
        assert!(h.try_connection(i,DVec3::ZERO,0.,Some(1),BusId::Player,&buses,&ix,&world));
        assert_eq!(h.pax(i).unwrap().stop,Some(1));
        assert_eq!(h.pax(i).unwrap().dest.as_deref(),Some("Cidade"));
        assert_eq!(h.bus_for(i,1,&buses,&ix),None);
        buses.push(bus(&root,BusId::Ai(2),"Destino",DVec3::ZERO));ix.insert(BusId::Ai(2),1);
        h.stops.get_mut(&1).unwrap().buses.push((BusId::Ai(2),true));
        assert_eq!(h.bus_for(i,1,&buses,&ix).map(|b|b.0),Some(BusId::Ai(2)));
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn connection_waiter_does_not_hail_the_bus_it_just_left() {
        let (root,mut h,_,i)=fixture("hail-origin");
        h.stops.insert(2,stop(DVec3::new(10.,0.,0.)));
        let p=h.pax_mut(i).unwrap();p.stop=Some(2);p.line=Some(0);p.dest=Some("Cidade".into());
        p.task=Task::WaitingForBus;p.transfer_from=Some(BusId::Player);
        h.people[i].position=DVec3::new(10.,0.,0.);
        let original=bus(&root,BusId::Player,"Destino",DVec3::new(8.,0.,0.));
        assert_eq!(h.visual_hail_bus(i,&[original.clone()]),None);
        let mut other=original.clone();other.id=BusId::Ai(2);
        assert_eq!(h.visual_hail_bus(i,&[original,other]),Some((BusId::Ai(2),false,DVec3::new(8.,0.,0.))));
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn mirrored_service_recovers_one_unique_destination_despite_different_addon_hof_hash() {
        let (root,mut h,_world,i)=fixture("mirror-unique-hof-destination");
        h.stops.insert(2,stop(DVec3::ZERO));
        let id=h.people[i].id;
        h.mirror_hail_intent(id,Some((2,Some(999_991),Some("cidade".into()))));
        assert_eq!(h.mirror_hail_intent.get(&id).and_then(|p|p.2),Some(0),
            "unique destination name must resolve a changed addon terminal list");

        let mut ambiguous=stop(DVec3::ZERO);
        ambiguous.lines.push(("CIDADE".into(),HashSet::from(["Outra".into()])));
        h.stops.insert(3,ambiguous);
        h.mirror_hail_intent(id,Some((3,Some(999_992),Some("cidade".into()))));
        assert!(h.mirror_hail_intent.get(&id).is_some_and(|p|p.2.is_none()),
            "duplicate destination names must not authorize a guessed service");
        std::fs::remove_dir_all(root).unwrap();
    }
    #[test]
    fn mirrored_waiter_hails_a_bus_explicitly_serving_the_stop_without_a_hof_label() {
        let (root,mut h,_world,i)=fixture("mirror-hail-served-no-hof");
        h.stops.insert(2,stop(DVec3::ZERO));
        h.people[i].remote=true;
        let id=h.people[i].id;
        h.mirror_wait.insert(id,(2,0));
        h.mirror_hail_intent.insert(id,(2,None,None,Some("Cidade".into())));
        let mut vehicle=bus(&root,BusId::Player,"Destino",DVec3::new(0.,-75.,0.));
        vehicle.terminus=None;
        vehicle.served=Some(2);
        vehicle.speed=6.0;
        assert_eq!(h.mirror_bus_fit(id,&vehicle,h.people[i].position),Some(true),
            "the host explicitly serving this stop must not be rejected only because the HOF is pending");
        assert_eq!(h.visual_mirror_hail_bus(i,&[vehicle.clone()]),
            Some((BusId::Player,true,vehicle.pos)));
        // A bus passing the stop without serving it is not enough evidence.
        vehicle.served=None;
        assert_eq!(h.mirror_bus_fit(id,&vehicle,h.people[i].position),Some(false));
        std::fs::remove_dir_all(root).unwrap();
    }
    #[test]
    fn passengers_signal_before_the_60_metre_boarding_task_transition() {
        // In the old implementation the visual range started at the same
        // distance where pax_tick switches WaitingForBus to ToBus. The
        // gesture never had enough time to become visible.
        let (root, mut people, _world, i) = fixture("hail-before-boarding");
        people.stops.insert(2, stop(DVec3::ZERO));
        {
            let pax = people.pax_mut(i).unwrap();
            pax.stop = Some(2);
            pax.line = Some(0);
            pax.dest = Some("Cidade".into());
            pax.task = Task::WaitingForBus;
        }
        people.people[i].position = DVec3::ZERO;
        let mut vehicle = bus(&root, BusId::Player, "Destino", DVec3::new(0., -80., 0.));
        vehicle.speed = 8.;
        assert!(people.visual_hail_bus(i, &[vehicle.clone()]).is_some(),
            "waiting passenger should signal 20 metres before normal 60m bus recognition");
        vehicle.pos = DVec3::new(0., -110., 0.);
        assert!(people.visual_hail_bus(i, &[vehicle.clone()]).is_none());
        vehicle.pos = DVec3::new(0., -45., 0.);
        people.pax_mut(i).unwrap().task = Task::ToBus;
        people.pax_mut(i).unwrap().bus = Some(vehicle.id);
        people.pax_mut(i).unwrap().st = 2; // stationary at gather point, as in upstream #4356
        assert!(people.visual_hail_bus(i, &[vehicle.clone()]).is_some(),
            "a passenger recognized inside 60m but still standing must signal");
        people.pax_mut(i).unwrap().task = Task::WalkingToBus;
        people.pax_mut(i).unwrap().st = 1; // actually walking
        assert!(people.visual_hail_bus(i, &[vehicle]).is_none(),
            "must not signal after actually walking to the door");
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn cooperative_host_reclaims_only_a_valid_waiting_connection() {
        let (root,mut h,world,_) = fixture("host-reclaim");
        let mut s=stop(DVec3::new(10.,0.,0.));
        s.spots.push(WaitSpot { pos: DVec3::new(10.,0.,0.), face: 0., height: 0. });
        s.taken.push(false);
        let key=PeopleSim::hail_line_key(&s.lines[0].1);
        h.stops.insert(2,s);
        assert!(h.adopt_returned_connection(&world,0,2,Some(key+1),
            Some("Cidade".into()),7,DVec3::new(10.,0.,0.),0.,2).is_none());
        assert!(h.adopt_returned_connection(&world,0,2,Some(key),
            Some("Cidade".into()),7,DVec3::new(100.,0.,0.),0.,2).is_none());
        let id=h.adopt_returned_connection(&world,0,2,Some(key),
            Some("Cidade".into()),7,DVec3::new(10.,0.,0.),0.,2).unwrap();
        let pax=h.people.iter().find(|p|p.id==id).and_then(|p|
            if let State::Pax(x)=&p.state {Some(x.as_ref())}else{None}).unwrap();
        assert_eq!(pax.task,Task::WaitingForBus);
        assert_eq!(pax.stop,Some(2));
        assert_eq!(pax.dest.as_deref(),Some("Cidade"));
        assert_eq!(pax.transfer_count,2,"host handback must not reset the upstream lifetime cap");
        assert_eq!(pax.transfer_from,Some(BusId::Ai(remote_bus_id(7))));
        assert!(h.stops[&2].taken[0]);
        assert!(h.adopt_returned_connection(&world,0,2,Some(key),
            Some("Cidade".into()),7,DVec3::new(10.,0.,0.),0.,2).is_none());
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn upstream_connections_require_client_handback_capability_and_ignore_mirrors() {
        let (root,mut h,world,i)=fixture("authority");
        h.stops.insert(2,stop(DVec3::X*10.));
        h.mirror=true;
        let seed=h.rng;
        assert!(!h.try_connection(i,DVec3::ZERO,0.,Some(1),BusId::Player,&[],&HashMap::new(),&world));
        assert_eq!(h.rng,seed);
        h.return_capable=true;
        assert!(h.try_connection(i,DVec3::ZERO,0.,Some(1),BusId::Player,&[],&HashMap::new(),&world));
        h.people[i].remote=true;
        let seed=h.rng;
        assert!(!h.try_connection(i,DVec3::ZERO,0.,Some(1),BusId::Player,&[],&HashMap::new(),&world));
        assert_eq!(h.rng,seed);
        std::fs::remove_dir_all(root).unwrap();
    }
    #[test]
    fn cooperative_client_drops_only_a_confirmed_waiting_connection() {
        let (root,mut h,_,i)=fixture("client-return");
        let id=h.people[i].id;
        h.pax_mut(i).unwrap().task=Task::WaitingForBus;
        assert!(!h.finish_returned_connection(id));
        h.pax_mut(i).unwrap().transfer_from=Some(BusId::Player);
        h.pax_mut(i).unwrap().transfer_count=1;
        assert!(h.finish_returned_connection(id));
        assert!(!h.finish_returned_connection(id));
        assert!(h.people.iter().all(|p|p.id!=id));
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn offset_platform_door_completes_boarding_without_stop_box() {
        let (root, mut h, world, i) = fixture("offset-platform-boarding");
        let bus = bus(&root, BusId::Player, "Destino", DVec3::ZERO);
        let mut platform = stop(DVec3::new(5.0, 0.0, 0.0));
        platform.buses.push((BusId::Player, false));
        h.stops.insert(1, platform);
        let at_door = DVec3::new(2.0, 0.0, 0.0);
        h.people[i].position = at_door;
        let p = h.pax_mut(i).unwrap();
        p.pos = at_door;
        p.stop = Some(1);
        p.bus = Some(BusId::Player);
        p.task = Task::WalkingToBus;
        p.seat = Some(0);
        p.door = Some(0);
        p.st = 3;
        let buses = vec![bus];
        let ix = HashMap::from([(BusId::Player, 0)]);
        assert!(!h.in_stop_box(1, BusId::Player));
        assert!(h.can_walk_to_stopped_bus(i, 1, &buses[0]),
            "the final gate must use the same validated curb-offset fallback as the approach");
        h.task_to_bus(i, &buses, &ix, &world);
        assert_eq!(h.pax(i).unwrap().task, Task::InBusToPlace);
        assert_eq!(h.pax(i).unwrap().seat, Some(0));
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn offset_platform_cannot_board_from_opposite_side_or_moving_bus() {
        let (root, mut h, world, i) = fixture("offset-platform-guard");
        let mut bus = bus(&root, BusId::Player, "Destino", DVec3::ZERO);
        let mut platform = stop(DVec3::new(5.0, 0.0, 0.0));
        platform.buses.push((BusId::Player, false));
        h.stops.insert(1, platform);
        let ix = HashMap::from([(BusId::Player, 0)]);
        for (pos, speed) in [(DVec3::new(-2.0, 0.0, 0.0), 0.0), (DVec3::new(2.0, 0.0, 0.0), 1.0)] {
            h.people[i].position = pos;
            let p = h.pax_mut(i).unwrap();
            p.pos = pos;
            p.stop = Some(1);
            p.bus = Some(BusId::Player);
            p.task = Task::WalkingToBus;
            p.seat = Some(0);
            p.door = Some(0);
            p.st = 3;
            bus.speed = speed;
            assert!(!h.can_walk_to_stopped_bus(i, 1, &bus));
            h.task_to_bus(i, std::slice::from_ref(&bus), &ix, &world);
            assert_eq!(h.pax(i).unwrap().task, Task::WalkingToBusstop,
                "no shortcut across the road or to an in-motion bus");
            assert_eq!(h.pax(i).unwrap().seat, None);
        }
        std::fs::remove_dir_all(root).unwrap();
    }

    #[test]
    fn alighter_walks_waits_and_boards_another_bus_without_spawning_a_duplicate() {
        let (root,mut h,world,i)=fixture("journey");
        let mut origin_stop=stop(DVec3::new(2.,0.,0.));
        origin_stop.lines[0].1=HashSet::from(["Origem".into()]);
        h.stops.insert(1,origin_stop);
        h.stops.insert(2,stop(DVec3::new(12.,0.,0.)));
        let mut buses=vec![bus(&root,BusId::Player,"Origem",DVec3::ZERO)];
        let mut ix=HashMap::from([(BusId::Player,0)]);
        let mut regs=HashMap::from([(BusId::Player,BusAtStops{next:Some(1),..Default::default()})]);
        let p=h.pax_mut(i).unwrap();p.inside=Some(BusId::Player);p.bus=Some(BusId::Player);
        p.task=Task::InBusToExit;p.st=7;p.door=Some(0);p.pos=DVec3::new(2.,0.,0.);
        let id=h.people[i].id;let n=h.people.len();let mut remove=Vec::new();
        h.task_to_exit(i,&buses,&ix,&regs,&world,&mut remove);
        assert_eq!(h.pax(i).unwrap().task,Task::WalkingToBusstop);
        assert_eq!(h.pax(i).unwrap().stop,Some(2));
        let mut ticket=false;
        for _ in 0..2400 {
            h.time+=1./60.;h.pax_tick(i,1./60.,&world,&buses,&ix,&regs,None,&mut ticket,&mut remove);
            if h.pax(i).unwrap().task==Task::WaitingForBus { break; }
        }
        assert_eq!(h.pax(i).unwrap().task,Task::WaitingForBus);
        assert!((h.pax(i).unwrap().pos.x-12.).abs()<0.3);
        buses.push(bus(&root,BusId::Ai(2),"Destino",DVec3::new(10.,0.,0.)));
        buses[1].served=Some(2);ix.insert(BusId::Ai(2),1);
        regs=h.register_buses(&buses,0.);
        for _ in 0..2400 {
            h.time+=1./60.;h.pax_tick(i,1./60.,&world,&buses,&ix,&regs,None,&mut ticket,&mut remove);
            if h.pax(i).unwrap().inside==Some(BusId::Ai(2)) { break; }
        }
        assert_eq!(h.pax(i).unwrap().inside,Some(BusId::Ai(2)));
        assert_eq!(h.people[i].id,id);assert_eq!(h.people.len(),n);assert!(remove.is_empty());
        std::fs::remove_dir_all(root).unwrap();
    }
}

#[cfg(test)]
#[path = "upstream_connection_tests.rs"]
mod upstream_connection_tests;

#[cfg(test)]
#[path = "mirror_boarding_tests.rs"]
mod mirror_boarding_tests;

