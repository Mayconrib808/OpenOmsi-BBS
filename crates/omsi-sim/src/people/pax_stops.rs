//! Passengers at the stops: the buses standing there, who boards which, the waiting places.

use super::*;

// For a two-sided stop, choose the passenger's physical side before the doors
// open. A stop box may lie on the centreline or behind a platform.
fn platform_side(local_x: f32) -> Option<f32> {
    (local_x.is_finite() && local_x.abs() > 0.75).then(|| local_x.signum())
}

fn boarding_side(side: u8, left_hand: bool, local_x: f32) -> Option<f32> {
    match side {
        0 | 1 => Some(if left_hand != (side == 1) { -1.0 } else { 1.0 }),
        _ => platform_side(local_x),
    }
}

pub(super) fn entry_on_platform(side: Option<f32>, door_side: f32) -> bool {
    side.is_none_or(|wanted| wanted == door_side)
}

/// Tolerate stop-pole placement without treating the opposite road as a stop.
fn tolerant_stop_box(lateral: f64, along: f64, height: f64, length: f32) -> bool {
    let reach = (f64::from(length.max(0.0)) + 8.0).clamp(10.0, 34.0);
    lateral.is_finite() && along.is_finite() && height.is_finite()
        && lateral.abs() <= 4.0 && along.abs() <= reach && height.abs() <= 3.0
}
#[cfg(test)]
mod tolerant_stop_box_tests {
    use super::tolerant_stop_box;
    #[test]
    fn same_platform_before_and_after_pole_can_board() {
        assert!(tolerant_stop_box(1.5, 9.0, 0.0, 5.0));
        assert!(tolerant_stop_box(-2.0, -9.0, 0.0, 5.0));
    }
    #[test]
    fn rejects_opposite_road_other_floor_and_far_stop() {
        assert!(!tolerant_stop_box(6.5, 2.0, 0.0, 5.0));
        assert!(!tolerant_stop_box(1.0, 2.0, 4.0, 5.0));
        assert!(!tolerant_stop_box(1.0, 40.0, 0.0, 5.0));
    }
}

fn custom_ticket_buy(percent:i32,roll:f32)->Option<bool>{
    (percent>=0).then(||percent>=100 || (percent>0 && roll<percent as f32/100.0))
}
#[cfg(test)]
mod ticket_chance_2211_tests{
    use super::*;
    #[test] fn endpoints_and_native_policy(){
        for i in 0..=1000{let r=i as f32/1000.;assert_eq!(custom_ticket_buy(-1,r),None);assert_eq!(custom_ticket_buy(0,r),Some(false));assert_eq!(custom_ticket_buy(100,r),Some(true));}
    }
    #[test] fn percentage_is_of_all_passengers_not_only_non_stampers(){
        let n=(0..10000).filter(|i|custom_ticket_buy(37,*i as f32/10000.)==Some(true)).count();assert_eq!(n,3700);
    }
}

#[cfg(test)]
mod hail_range_2212_tests{
    use super::*;
    #[test] fn nearby_approach_only(){
        let f=DVec2::Y;
        assert!(PeopleSim::visual_hail_range(DVec3::new(3.,-50.,0.),f));
        assert!(PeopleSim::visual_hail_range(DVec3::new(3.,-80.,0.),f));
        assert!(!PeopleSim::visual_hail_range(DVec3::new(3.,-100.,0.),f));
        assert!(!PeopleSim::visual_hail_range(DVec3::new(35.,-20.,0.),f));
        assert!(!PeopleSim::visual_hail_range(DVec3::new(0.,30.,0.),f));
        assert!(!PeopleSim::visual_hail_range(DVec3::new(0.,-20.,12.),f));
    }
}
impl PeopleSim { pub(crate) fn visual_hail_range(d: DVec3, forward: DVec2) -> bool {
        d.is_finite()
            && // Passengers leave WaitingForBus and head toward the gather point as
            // soon as a compatible bus enters the 60 m registration radius.
            // A 60 m *visual* radius gave the arm no frame to rise.
            // Signal from 60-90 m while the passenger is still waiting.
            d.length_squared() <= 90.0 * 90.0
            && d.truncate().dot(forward) <= 12.0
            && (d.x * forward.y - d.y * forward.x).abs() <= 14.0
            && d.z.abs() < 8.0
    }}
impl PeopleSim {
    /// Prefer an approaching compatible bus over a parked one, even when that
    /// parked bus is closer to the same stop. Visual-only: no route selection,
    /// passenger booking, door or seat state is changed.
    pub(crate) fn visual_hail_target_order(
        a_speed: f64, a_distance_squared: f64,
        b_speed: f64, b_distance_squared: f64,
    ) -> std::cmp::Ordering {
        let a_approaching = a_speed.is_finite() && a_speed > 0.08;
        let b_approaching = b_speed.is_finite() && b_speed > 0.08;
        b_approaching.cmp(&a_approaching)
            .then_with(|| a_distance_squared.total_cmp(&b_distance_squared))
    }
}
impl PeopleSim {
    /// Cosmetic recognition before door/path availability. Does not reserve a place,
    /// choose a task or change which bus anybody actually boards.
    pub fn visual_hail_bus(&self, i: usize, buses: &[BusNow]) -> Option<(BusId, bool, DVec3)> {
        let p = self.pax(i)?;
        // Passengers waiting at the stop can signal. Once a bus has been chosen they may
        // wait at the gather point or at a shut door with their feet still; those states
        // must signal too. Turning a walking pose would slide the feet sideways, so a
        // passenger on the way there (state 1) is left out (#4356).
        if p.inside.is_some()
            || !matches!(
                p.task,
                Task::WaitingForBus | Task::ToBus | Task::WalkingToBus
            )
            || (p.task != Task::WaitingForBus && !matches!(p.st, 2 | 3))
        {
            return None;
        }
        let committed = p.task != Task::WaitingForBus;
        let stop = p.stop?;
        let s = self.stops.get(&stop)?;
        let heading = s.heading.to_radians();
        let forward = DVec2::new(heading.sin(), heading.cos());
        // A passenger still waiting matches by route; one committed to a bus hails that
        // bus only, as before the foot-sliding fix (#4356).
        let termini = if committed {
            None
        } else {
            Some(&s.lines.get(p.line?)?.1)
        };
        buses
            .iter()
            .filter(|b| {
                if p.transfer_from == Some(b.id) || matches!(b.takes, Takes::Nobody) {
                    return false;
                }
                let d = b.pos - s.pos;
                if !Self::visual_hail_range(d, forward)
                    || (b.pos - self.people[i].position).length_squared() > 90.0 * 90.0
                    || b.fwd().dot(forward) <= 0.0
                    || b.served.is_some_and(|id| id != stop)
                {
                    return false;
                }
                if b.route.as_ref().is_some_and(|r| r.is_last_stop(s)) {
                    return false;
                }
                match termini {
                    Some(termini) => b.terminus.as_deref().is_some_and(|term| {
                        fit(stop, s, p.dest.as_deref(), termini, term, &b.takes)
                            .or_else(|| b.route.as_ref().and_then(|r| r.takes_waiting_for(termini)))
                            .is_some()
                    }),
                    None => p.bus == Some(b.id),
                }
            })
            .min_by(|a, b| {
                (a.pos - self.people[i].position)
                    .length_squared()
                    .total_cmp(&(b.pos - self.people[i].position).length_squared())
            })
            .map(|b| (b.id, b.speed.abs() > 0.08, b.pos))
    }
    /// Respect the map's side setting, as the vehicle's AI door scripts do.
    /// At two-sided stops, use this passenger's side rather than the stop box.
    pub(super) fn preferred_entry_side(
        &self,
        stop: i64,
        bn: &BusNow,
        position: DVec3,
    ) -> Option<f32> {
        let s = self.stops.get(&stop)?;
        let left = LEFT_HAND.load(std::sync::atomic::Ordering::Relaxed);
        let wanted = boarding_side(s.side, left, bn.to_local(position).x);
        if s.side == 0
            && wanted.is_some_and(|w| {
                !bn.cabin
                    .entries
                    .iter()
                    .any(|d| d.point.is_some() && d.side == w)
            })
        {
            // Ordinary kerb stops (side 0) must allow buses with entries only on the opposite
            // side (e.g. RHD buses on LHD maps, or LHT maps without a global [lht] tag) to serve
            // passengers through their existing doors (#4062).
            return None;
        }
        wanted
    }

    /// The passenger of person `i`, if it is one.
    pub fn pax(&self, i: usize) -> Option<&Pax> {
        match &self.people[i].state {
            State::Pax(p) => Some(p),
            _ => None,
        }
    }

    pub fn pax_mut(&mut self, i: usize) -> Option<&mut Pax> {
        match &mut self.people[i].state {
            State::Pax(p) => Some(p),
            _ => None,
        }
    }

    /// The stops as the buses see them this frame (sub_61f93c / sub_61f238), and the
    /// odometers of the buses.
    pub fn register_buses(&mut self, buses: &[BusNow], dt: f32) -> HashMap<BusId, BusAtStops> {
        let mut out: HashMap<BusId, BusAtStops> = HashMap::new();
        for s in self.stops.values_mut() {
            s.buses.clear();
        }
        let mut ids: Vec<i64> = self.stops.keys().copied().collect();
        ids.sort_unstable();
        for bn in buses {
            let km = self.odometer.entry(bn.id).or_insert(0.0);
            *km += bn.speed.abs() * dt as f64 / 1000.0;
            let mut reg = BusAtStops::default();
            let mut request_distance = 500.0;
            for id in &ids {
                let s = &self.stops[id];
                let d = bn.pos - s.pos;
                let dist = d.length();
                // (the stop to request is wanted only by a bus whose next stop nobody knows; a
                // stop beyond that and out of reach costs nothing more, as before)
                let wants_request = bn.next_stop.is_none() && dist < request_distance;
                if !wants_request && !(dist < 60.0) {
                    continue;
                }
                let sh = s.heading.to_radians();
                let (s_fwd, s_right) = (
                    DVec2::new(sh.sin(), sh.cos()),
                    DVec2::new(sh.cos(), -sh.sin()),
                );
                let same_way = bn.fwd().dot(s_fwd) > 0.0;
                // Without a route, use the nearest stop ahead, not the one just left.
                if wants_request && same_way && d.truncate().dot(s_fwd) <= 25.0 {
                    request_distance = dist;
                    reg.request_next = Some(RequestStop {
                        id: *id,
                        name: s.name.clone(),
                        alias: s.alias.clone(),
                        pos: s.pos,
                    });
                }
                if !(dist < 60.0) {
                    continue;
                }
                reg.near.push(*id);
                // A scheduled AI already knows its next stop. Nearby platforms must not
                // overwrite that identity according to their object-id sort order.
                // Keep the original geometric fallback for the player and unknown trips.
                let matches_trip = !matches!(bn.id, BusId::Ai(_))
                    || bn.next_stop.as_ref().is_none_or(|next| next.id == *id);
                if same_way && matches_trip {
                    let now_scheduled = bn.next_stop.as_ref().is_some_and(|next| next.id == *id);
                    let old_scheduled = reg.next.is_some_and(|prev|
                        bn.next_stop.as_ref().is_some_and(|next| next.id == prev));
                    let old_distance = reg.next.and_then(|prev| self.stops.get(&prev))
                        .map_or(f64::INFINITY, |old| (bn.pos - old.pos).length());
                    if reg.next.is_none() || (now_scheduled && !old_scheduled)
                        || (now_scheduled == old_scheduled && dist < old_distance) {
                        reg.next = Some(*id);
                    }
                }
                // Active timetable service belongs to one platform, not every nearby
                // stop with the same destination (including the opposite carriageway).
                if bn.served.is_some_and(|served| served != *id) {
                    continue;
                }
                // a bus not in service, or at its own terminus, empties and takes nobody
                // (0x61f3e3); one in free drive only lets its riders off. So does one at the
                // last stop of the IBIS route it is set to, whatever the destination shown.
                let ends_route = bn.route.as_ref().is_some_and(|r| r.is_last_stop(s));
                match if ends_route {
                    AtStop::Empties
                } else {
                    at_stop(*id, s, bn.terminus.as_deref(), &bn.takes)
                } {
                    AtStop::Empties => {
                        reg.all_exit = true;
                        continue;
                    }
                    AtStop::Passes => continue,
                    AtStop::Serves => {}
                }
                // An AI bus actively boarding this exact timetable stop is at its berth,
                // even when the pole/stop box is offset across a BRT platform. The old
                // 2 m box rejected it, leaving passengers waiting forever.
                let scheduled_here = bn.served == Some(*id);
                if same_way || scheduled_here {
                    let lateral = d.truncate().dot(s_right);
                    let along = d.truncate().dot(s_fwd);
                    let in_box = scheduled_here
                        || (same_way && tolerant_stop_box(lateral, along, d.z, s.length));
                    self.stops.get_mut(id).unwrap().buses.push((bn.id, in_box));
                }
            }
            // a timetable bus boarding at a stop none of these know: its riders get off at
            // its timetable's stop (#1593)
            if reg.next.is_none() {
                reg.next = bn.served;
            }
            out.insert(bn.id, reg);
        }
        out
    }

    /// sub_61c33c: the bus at stop `stop` person `i` gets into, and why: with a line record,
    /// the nearest of the buses listed whose terminus goes there - else the nearest whose
    /// duty takes them there (`fit`); without, the first listed.
    pub fn bus_for(
        &self,
        i: usize,
        stop: i64,
        buses: &[BusNow],
        bus_ix: &HashMap<BusId, usize>,
    ) -> Option<(BusId, Fit)> {
        let s = self.stops.get(&stop)?;
        let p = self.pax(i)?;
        match p.line.and_then(|k| s.lines.get(k)) {
            None => s.buses.iter().find_map(|(id, _)| {
                if p.transfer_from == Some(*id) {
                    return None;
                }
                let bn = bus_ix.get(id).map(|k| &buses[*k])?;
                let why = if p.host_destination {
                    super::pax::duty_destination_fit(stop, s, p.dest.as_deref(), &bn.takes)?
                } else { Fit::Any };
                let side = self.preferred_entry_side(stop, bn, self.people[i].position);
                if self.wheelchairs.is_chair(self.people[i].id)&&!self.wheelchairs.supports_bus(*id,side){return None;}
                bn.cabin.entries.iter().any(|door| door.point.is_some() && entry_on_platform(side, door.side))
                    .then_some((*id, why))
            }),
            Some((_, termini)) => best_bus(s.buses.iter().filter_map(|(id, _)| {
                if p.transfer_from == Some(*id) {
                    return None;
                }
                let bn = bus_ix.get(id).map(|k| &buses[*k])?;
                let side = self.preferred_entry_side(stop, bn, self.people[i].position);
                if self.wheelchairs.is_chair(self.people[i].id)&&!self.wheelchairs.supports_bus(*id,side){return None;}
                if !bn.cabin.entries.iter().any(|door| door.point.is_some() && entry_on_platform(side, door.side)) {
                    return None;
                }
                // (or the destination of another route of its service ending where its own
                // does: a circular's people wait for the stop it ends at)
                // The HOF terminus can arrive after the timetable route. Do
                // not short-circuit before trying that route, otherwise the
                // bus can be eligible to hail but cannot actually board.
                let f = bn.terminus.as_deref()
                    .and_then(|term|fit(stop, s, p.dest.as_deref(), termini, term, &bn.takes))
                    .or_else(|| bn.route.as_ref().and_then(|r| r.takes_waiting_for(termini)))?;
                Some((*id, f, (bn.pos - self.people[i].position).length()))
            })),
        }
    }

    /// The floor person `i` stands on while waiting at a stop, or walking back to their place
    /// there: the floor of their waiting place (a seat's `[passpos]` is the hip, its floor
    /// the seat's height lower, as `Task::WalkingToBusstop` aims for it), else the stop's
    /// own height. None for anybody else. The ground only lifts a standing place's floor (see
    /// `raised_by_ground`), never lowers it: at a sloped kerb it found the road.
    pub fn waiting_height(&self, i: usize) -> Option<f64> {
        let p = self.pax(i)?;
        if p.inside.is_some() || !matches!(p.task, Task::WaitingForBus | Task::WalkingToBusstop) {
            return None;
        }
        let s = self.stops.get(&p.stop?)?;
        Some(match p.spot.and_then(|k| s.spots.get(k)) {
            Some(sp) => place_floor(sp, s.pos.z),
            None => s.pos.z,
        })
    }

    /// A small curb-offset/traffic stop can be reached without collecting the
    /// opposite platform. Normal route, destination, capacity and door rules still apply.
    pub fn can_walk_to_stopped_bus(&self, i: usize, stop: i64, bn: &BusNow) -> bool {
        let Some(platform) = self.stops.get(&stop) else { return false; };
        if bn.speed.abs() > 0.28 || bn.served.is_some_and(|id| id != stop) { return false; }
        let heading = platform.heading.to_radians();
        if bn.fwd().dot(DVec2::new(heading.sin(), heading.cos())) < 0.7 { return false; }
        let person = self.people[i].position;
        let local = bn.to_local(person);
        if local.x.abs() > 6.0 || (person.z - bn.pos.z).abs() > 1.8 { return false; }
        let side = self.preferred_entry_side(stop, bn, person);
        bn.cabin.entries.iter().enumerate().any(|(index, door)| {
            door.point.is_some() && bn.entry_open.get(index).copied().unwrap_or(false)
                && entry_on_platform(side, door.side)
                // The door and waiting person must be on the same physical side.
                && local.x * door.side >= 0.5
                && (bn.world(door.outside) - person).length() <= 18.0
        })
    }

    /// Whether person `i` waits on (or walks back to) a seat at their stop: its floor is the
    /// bench's own, which a pavement beside it must not lift.
    pub fn waits_seated(&self, i: usize) -> bool {
        let Some(p) = self.pax(i) else { return false };
        let spot = p
            .stop
            .and_then(|s| self.stops.get(&s))
            .zip(p.spot)
            .and_then(|(s, k)| s.spots.get(k));
        spot.is_some_and(|sp| sp.height != 0.0)
    }

    /// Whether the bus stands in the stop's box (the flag of its entry, sub_61ee18).
    pub fn in_stop_box(&self, stop: i64, bus: BusId) -> bool {
        self.stops
            .get(&stop)
            .is_some_and(|s| s.buses.iter().any(|b| b.0 == bus && b.1))
    }

    pub fn listed_at(&self, stop: i64, bus: BusId) -> bool {
        self.stops
            .get(&stop)
            .is_some_and(|s| s.buses.iter().any(|b| b.0 == bus))
    }

    /// sub_7e910c: a free place of the bus (none free: nobody gets on). `off`: the places
    /// its scripts have switched off (#721), which nobody takes. Unlike OMSI's pick among
    /// all the free places, a seat comes first: a standing place only by `stand_chance`
    /// or once the seats are full.
    pub fn reserve_place(&mut self, bus: BusId, places: &[Seat], off: &[bool]) -> Option<usize> {
        let n = places.len();
        let seats = self.seats.entry(bus).or_insert_with(|| vec![false; n]);
        if seats.len() < n {
            seats.resize(n, false);
        }
        let (sit, stand): (Vec<usize>, Vec<usize>) = (0..n)
            .filter(|k| !seats[*k] && !off.get(*k).copied().unwrap_or(false))
            .partition(|k| places[*k].seated);
        let free =
            if stand.is_empty() || (!sit.is_empty() && self.rand_f() as f32 >= self.stand_chance) {
                sit
            } else {
                stand
            };
        if free.is_empty() {
            return None;
        }
        let k = free[(self.rand() as usize) % free.len()];
        self.seats.get_mut(&bus).unwrap()[k] = true;
        Some(k)
    }

    pub fn reserve_by_a_door(
        &mut self,
        bus: BusId,
        places: &[Seat],
        off: &[bool],
        doors: &[Door],
    ) -> Option<usize> {
        let taken = self.seats.get(&bus);
        let free = |k: usize| {
            !taken.is_some_and(|t| t.get(k).copied().unwrap_or(false))
                && !off.get(k).copied().unwrap_or(false)
        };
        let gap = |s: &Seat| {
            doors
                .iter()
                .filter(|d| d.point.is_some() && d.group == s.group)
                .map(|d| d.inside.truncate().distance(s.pos.truncate()))
                .fold(f32::INFINITY, f32::min)
        };
        let k = (0..places.len())
            .filter(|&k| !places[k].seated && free(k))
            .min_by(|&a, &b| gap(&places[a]).total_cmp(&gap(&places[b])))?;
        if !gap(&places[k]).is_finite() {
            return None;
        }
        let n = places.len();
        let seats = self.seats.entry(bus).or_insert_with(|| vec![false; n]);
        if seats.len() < n {
            seats.resize(n, false);
        }
        seats[k] = true;
        Some(k)
    }

    /// sub_5ce4e0: stamp (stamper_prop) or buy (ticketbuy_prop) at a bus that has a
    /// validator / a cash desk, else nothing to do; the ticket bought (sub_5ce2dc).
    pub fn decide_pax_ticket(&mut self, i: usize, bn: &BusNow) -> (u8, u8) {
        let Some(tp) = self.tickets.clone() else {
            return (TICKET_NONE, 0);
        };
        let mut r = self.rand_f() as f32;
        let custom=TICKET_CHANCE_PERCENT.load(std::sync::atomic::Ordering::Relaxed);
        if custom>=0 && bn.cabin.sale.is_some() {
            if custom_ticket_buy(custom,r).unwrap_or(false) {
                let age=self.people[i].age;
                return (TICKET_BUY,self.pick_ticket(age).map_or(0,|t|(t+1).min(255)as u8));
            }
            // Non-buyers may still validate their pass, preserving its relative share.
            return if !bn.cabin.stampers.is_empty() && (self.rand_f() as f32) < tp.stamper_prop { (TICKET_STAMP,0) } else { (TICKET_NONE,0) };
        }
        if !bn.cabin.stampers.is_empty() {
            if r < tp.stamper_prop {
                return (TICKET_STAMP, 0);
            }
            r -= tp.stamper_prop;
        }
        // (the sale also needs the option on, `boarding` not "walk")
        if bn.cabin.sale.is_some()
            && r < tp.ticketbuy_prop
            && !self.boarding.eq_ignore_ascii_case("walk")
        {
            let age = self.people[i].age;
            if let Some(t) = self.pick_ticket(age) {
                return (TICKET_BUY, (t + 1).min(255) as u8);
            }
            return (TICKET_BUY, 0);
        }
        (TICKET_NONE, 0)
    }

    pub fn free_spot(&mut self, stop: i64, k: usize) {
        if let Some(t) = self.stops.get_mut(&stop).and_then(|s| s.taken.get_mut(k)) {
            *t = false;
        }
    }

    /// sub_61c8d8: a free waiting place of the stop, at random.
    pub fn take_spot(&mut self, stop: i64) -> Option<usize> {
        // Stops a few metres apart (both sides of a bus station's platform, a stop and its
        // copy for another line) find the same objects' places, and each kept its own list of
        // who stands where (as Omsi.exe's 0x61c8d8 does), so two or three people stood in
        // one another. A place somebody of another stop stands on is not free (nor one of the
        // stop's own a few centimetres from a taken one: objects placed twice).
        let s = self.stops.get(&stop)?;
        let (pos, reach) = (s.pos, 40.0_f64.max(s.length as f64 + 15.0) * 2.0);
        let elsewhere: Vec<DVec3> = self
            .stops
            .iter()
            .filter(|(_, o)| (o.pos - pos).length() < reach)
            .flat_map(|(_, o)| {
                o.spots
                    .iter()
                    .zip(&o.taken)
                    .filter(|(_, t)| **t)
                    .map(|(sp, _)| sp.pos)
            })
            .collect();
        let s = self.stops.get(&stop)?;
        let free: Vec<usize> = s
            .taken
            .iter()
            .enumerate()
            .filter(|(k, t)| {
                !**t && !elsewhere
                    .iter()
                    .any(|q| (*q - s.spots[*k].pos).truncate().length() < 0.4)
            })
            .map(|(k, _)| k)
            .collect();
        if free.is_empty() {
            return None;
        }
        let k = free[(self.rand() as usize) % free.len()];
        self.stops.get_mut(&stop).unwrap().taken[k] = true;
        Some(k)
    }
}

#[cfg(test)]
#[path = "brt_tests.rs"]
pub(crate) mod brt_tests;

#[cfg(test)]
#[path = "visual_hail_tests.rs"]
mod visual_hail_tests;
