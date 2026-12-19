//! AI road traffic: vehicles from `ailists.cfg` moving on the map's path network, the
//! traffic light programs of the junctions, and the population of cars around the player.
//!
//! The simulation is omsi-sim's `ai_traffic` (`TrafficSim`, which knows nothing of the
//! GPU); here it gets the loaded world's lanes and vehicle types, the population around
//! the player, the cars' pictures (`crate::view_sync::traffic`) and their sounds
//! (`crate::view_sync::traffic_audio`).

mod control;
mod mirror;
mod parked;
mod population;
mod responder;
mod setup;
mod table;
mod trains;

use anyhow::Result;
use glam::DVec3;
use hashbrown::HashMap;
use omsi_sim::ai_motion::{AiBody, MotionKind};
use omsi_sim::ai_traffic::TrafficSim;
use omsi_sim::ai_traffic::bus_service::BusService;
use omsi_sim::ai_traffic::setup::RandomTypes;
use omsi_sim::traffic::{AiState, LaneKind, Network};
use omsi_sim::{VehicleInstance, VehicleType};
use std::path::Path;
use std::sync::Arc;

use omsi_sim::ai_traffic::density::*;
use omsi_sim::ai_traffic::dormant::*;
use omsi_sim::ai_traffic::lights::*;
use omsi_sim::ai_traffic::model::*;
use omsi_sim::ai_traffic::viewer::*;
use omsi_sim::view_events::TrafficEvent;

pub(crate) use omsi_sim::ai_traffic::model::{
    AiCar, BusSetup, ParkPlan, PlayerBox, vehicle_bodies,
};
pub(crate) use omsi_sim::ai_traffic::viewer::Viewer;
pub(crate) use setup::warm_up;

struct ScriptEnvironment {
    values: [f32; 22],
    wind: glam::Vec3,
    street_cond: f32,
    snow_on_road: bool,
    standing_water: f32,
}

impl ScriptEnvironment {
    fn apply_road(&self, host: &mut omsi_sim::VehicleHost) {
        host.wind = self.wind;
        host.street_cond = self.street_cond;
        host.snow_on_road = self.snow_on_road;
        host.standing_water = self.standing_water;
    }
}

/// Validation of the unscheduled traffic content. Optional files which do not
/// exist are normal; only unreadable present files and failed vehicle loads
/// are reported. Keep a bounded list for the player, with full detail in logs.
#[derive(Default)]
pub(crate) struct TrafficContentReport {
    loaded: usize,
    failed: usize,
    config_errors: usize,
    examples: Vec<String>,
}

impl TrafficContentReport {
    fn record_model_failure(&mut self, file: &str) {
        self.failed += 1;
        self.record_example(file);
    }

    fn record_config_failure(&mut self, file: &str) {
        self.config_errors += 1;
        self.record_example(file);
    }

    fn record_example(&mut self, file: &str) {
        if self.examples.len() < 64 && !self.examples.iter().any(|old| old == file) {
            self.examples.push(file.to_owned());
        }
    }

    fn has_errors(&self) -> bool {
        self.failed != 0 || self.config_errors != 0
    }

    /// A single non-modal notification; traffic which did load remains usable.
    pub(crate) fn notice(&self, map_dir: &Path) -> Option<String> {
        if !self.has_errors() {
            return None;
        }
        let mut message = format!(
            "{}: {} / {}. {}: {}.",
            crate::coop::text("Modelos de tráfego carregados", "Traffic models loaded", "Geladene Verkehrsmodelle"),
            self.loaded,
            self.loaded + self.failed,
            crate::coop::text("Erros de configuração", "Configuration errors", "Konfigurationsfehler"),
            self.config_errors,
        );
        let details = format!(
            "Map: {}\nLoaded: {}\nFailed models: {}\nUnreadable traffic configuration files: {}\n\nAffected files (up to 64):\n{}\nSee the game log for the complete error details.\n",
            map_dir.display(),
            self.loaded,
            self.failed,
            self.config_errors,
            self.examples.join("\n"),
        );
        let saved = crate::lan::data_dir()
            .map(|dir| dir.join("traffic_content.txt"))
            .filter(|path| std::fs::write(path, details).is_ok());
        if let Some(path) = saved {
            message.push_str(&format!(" {}", path.display()));
        } else {
            message.push(' ');
            message.push_str(crate::coop::text(
                "Veja os arquivos com erro no log do jogo.",
                "See the affected files in the game log.",
                "Betroffene Dateien stehen im Spielprotokoll.",
            ));
        }
        Some(message)
    }
}

#[cfg(test)]
mod content_report_tests {
    use super::*;

    #[test]
    fn failures_are_reported_without_unbounded_or_duplicate_examples() {
        let mut report = TrafficContentReport::default();
        assert!(!report.has_errors());
        report.loaded = 2;
        report.record_config_failure("unsched_vehgroups.txt");
        for _ in 0..4 {
            report.record_model_failure("Vehicles/missing/car.ovh");
        }
        for n in 0..100 {
            report.record_model_failure(&format!("Vehicles/{n}.ovh"));
        }
        assert!(report.has_errors());
        assert_eq!(report.loaded, 2);
        assert_eq!(report.failed, 104);
        assert_eq!(report.config_errors, 1);
        assert_eq!(report.examples.len(), 64);
        assert_eq!(report.examples.iter().filter(|file| file.as_str() == "Vehicles/missing/car.ovh").count(), 1);
    }
}

/// The traffic simulation with what the game makes of it: the cars' sounds (played by the
/// view sync, `crate::view_sync::traffic_audio`). Everything of
/// the simulation reads through it (`Deref` to `TrafficSim`). The cars' pictures are the
/// view sync's (`TrafficView`, in `view_sync::SimView`): the traffic's own calls that put a
/// car on the road or take it off write down what the pictures have to follow (`events`),
/// replayed by `view_sync::apply_traffic`.
pub struct Traffic {
    pub(crate) content_report: TrafficContentReport,
    pub optional_features: omsi_cfg::optional_features::OptionalFeatures,
    pub illegal_parking_frequency: f32,
    /// Throttled feature diagnostics: never per vehicle or frame.
    last_feature_report: f32,
    pub sim: TrafficSim,
    pub greetings: omsi_sim::ai_traffic::greetings::Greetings,
    pub(crate) trolley_source: Option<crate::trolley_net::Source>,
    /// What the renders have to follow since the view last caught up, oldest first (see
    /// `TrafficEvent`).
    pub(crate) events: Vec<TrafficEvent>,
    /// Where the cars and their meshes are drawn, taken at each view sync (its buffers kept
    /// from one to the next; see `FrameSnapshot`).
    pub(crate) snapshot: omsi_sim::view_events::FrameSnapshot,
    /// What the snapshots sent the view of each car's looks (see `LookTracker`).
    pub(crate) looks: omsi_sim::view_events::LookTracker,
    /// What the cars' sounds read of them, taken at each audio update (see `SoundFrame`).
    pub(crate) sound_frame: omsi_sim::view_events::SoundFrame,
    /// `[sound_ai]` set of each car near the listener, by car id (see `audio`).
    pub(crate) sounds: HashMap<u64, omsi_audio::SoundSet>,
    pub(crate) greeting_horns: HashMap<u64, crate::view_sync::traffic_audio::GreetingHorn>,
    /// Sound sets of despawned cars, stopped at the next audio update.
    pub(crate) orphan_sounds: Vec<omsi_audio::SoundSet>,
    /// The bus the player rides in on foot, heard from inside: its whole `[sound]` set as
    /// the player's own bus is heard from its cab (#1286).
    pub(crate) riding_sounds: Option<(u64, omsi_audio::SoundSet)>,
    pub(crate) ridden: Option<u64>,
    /// `[sound_ai]` configurations by file.
    pub(crate) sound_cfgs: HashMap<std::path::PathBuf, Option<Arc<omsi_vehicle::SoundCfg>>>,
    /// Shared script environment for existing AI and for their next `{init}`.
    script_environment: Option<ScriptEnvironment>,
    /// What each vehicle definition (by its file) is heard with, its paths resolved once:
    /// a car waiting for its clips looked them all up on the disk again every frame, and a
    /// car without a usable sound configuration did so as long as it was near.
    pub(crate) sound_plans:
        HashMap<std::path::PathBuf, Option<Arc<crate::view_sync::traffic_audio::SoundPlan>>>,
    /// The traffic light lamps updated in turns far off (see `view_sync::traffic`): the
    /// frames counted, and the seconds each far lamp's script is owed, by script.
    pub(crate) lamp_turn: u32,
    pub(crate) lamp_owed: HashMap<usize, f32>,
    /// Every car as a row under an id of its own, written after each step (`write_table`):
    /// what the LAN host tells its clients.
    pub(crate) table: omsi_net::traffic_table::TrafficTable,
    /// The content folder the table names vehicle files by.
    pub(crate) table_root: std::path::PathBuf,
    /// Whether the table is written: only a LAN host reads it (set each frame by the caller).
    pub(crate) table_on: bool,
    /// The traffic time the buses' line and destination were last written to the table.
    pub(crate) table_meta_t: f32,
}

impl std::ops::Deref for Traffic {
    type Target = TrafficSim;
    fn deref(&self) -> &TrafficSim {
        &self.sim
    }
}

impl std::ops::DerefMut for Traffic {
    fn deref_mut(&mut self) -> &mut TrafficSim {
        &mut self.sim
    }
}

impl Traffic {
    /// The simulation, with no car heard yet (and none drawn: its `TrafficView` starts
    /// afresh where it is put in place).
    fn with_sim(sim: TrafficSim, root: &Path) -> Traffic {
        Traffic {
            sim,
            content_report: Default::default(),
            greetings: Default::default(),
            optional_features: Default::default(),
            illegal_parking_frequency: 0.8,
            last_feature_report: -60.0,
            trolley_source: None,
            events: Vec::new(),
            snapshot: Default::default(),
            looks: Default::default(),
            sound_frame: Default::default(),
            sounds: HashMap::new(),
            greeting_horns: HashMap::new(),
            orphan_sounds: Vec::new(),
            riding_sounds: None,
            ridden: None,
            sound_cfgs: HashMap::new(),
            script_environment: None,
            sound_plans: HashMap::new(),
            lamp_turn: 0,
            lamp_owed: HashMap::new(),
            table: Default::default(),
            table_root: root.to_path_buf(),
            table_on: false,
            table_meta_t: f32::NEG_INFINITY,
        }
    }

    /// Advance all cars by a frame (see `TrafficSim::advance`: in the traffic's fixed steps),
    /// then [`Traffic::after_step`].
    /// `player`: (centre, heading in degrees, half length, half width, speed) of the
    /// player's vehicle.
    pub fn tick(&mut self, dt: f32, player: Option<PlayerBox>) {
        self.sim.ai_bus_overtaking = self.optional_features.ai_bus_overtaking;
        self.sim.cars_yield_to_buses = self.optional_features.cars_yield_to_buses;
        // A rare event is sampled once per eligible lane, not per rendered frame.
        self.sim.illegal_parking_percent = if self.optional_features.illegal_parking {
            self.illegal_parking_frequency.clamp(0.0, 5.0)
        } else { 0.0 };
        self.sim.advance(dt, player);
        let role = if self.sim.mirror {omsi_sim::feature_audit::Role::Client}
                   else {omsi_sim::feature_audit::Role::Host};
        for (name,enabled) in [
            ("ai_bus_overtaking",self.optional_features.ai_bus_overtaking),
            ("cars_yield_to_buses",self.optional_features.cars_yield_to_buses),
            ("illegal_parking",self.optional_features.illegal_parking),
            ("dynamic_traffic",true),
            ("passenger_conversations",self.optional_features.passenger_ambient_talk),
            ("winter_clothing",self.optional_features.weather_clothing),
            ("bcs_events",self.optional_features.bcs_event_scenes),
        ] {omsi_sim::feature_audit::heartbeat(role,name,enabled);}
        if self.sim.time - self.last_feature_report >= 60.0 {
            self.last_feature_report = self.sim.time;
            let extended = self.sim.extended_density.road.len();
            let active_parks = self.sim.cars.iter().filter(|c| c.temporary_park.is_some()).count();
            log::info!("FEATURE DENSITY role={} active_street={} active_buses={} active_rail={} active_parked={} max_scheduled={} density_actual={:.3} density_map_baseline={:.3} density_factor={:.3} group_curves={} extended_day_groups={} event_outcomes_in_FEATURE_SUMMARY=true",
                if self.sim.mirror {"client_mirror"}else{"host"},
                self.sim.cars.iter().filter(|c| !c.is_bus() && !c.is_rail() && c.park.is_none()).count(),
                self.sim.cars.iter().filter(|c|c.is_bus()).count(),
                self.sim.cars.iter().filter(|c|c.is_rail()).count(),
                self.sim.cars.iter().filter(|c|c.park.is_some()).count(),
                self.sim.max_scheduled,
                self.sim.street_density(),self.sim.street_density_map(),self.sim.unsched_factor,
                self.sim.group_curves,extended);
            log::info!(
                "FEATURE AUDIT ai_bus_greeting_settings host_authoritative={} mirror={} ai_bus_greetings={} ai_driver_wave={} nearby_ai_buses={} action={}",
                !self.sim.mirror, self.sim.mirror,
                self.optional_features.ai_bus_greetings, self.optional_features.ai_driver_wave,
                self.sim.cars.iter().filter(|c| c.is_bus() && !c.is_rail()).count(),
                if self.sim.mirror {"check_host_game_log_for_horn"}
                else if !self.optional_features.ai_bus_greetings {"host_sound_disabled"}
                else {"await_player_horn_or_flash"},
            );
            log::info!(
                "FEATURE AUDIT traffic mirror={} total_ai={} ai_bus_overtaking={} cars_yield_to_buses={} illegal_parking={} frequency_percent={:.1} parked_events_active={} extra_traffic_density={} extended_day_groups={} extended_road_rules={} weekday={} public_holiday={} stock_group_curves={}",
                self.sim.mirror, self.sim.cars.len(), self.optional_features.ai_bus_overtaking,
                self.optional_features.cars_yield_to_buses, self.optional_features.illegal_parking,
                self.sim.illegal_parking_percent, active_parks, self.optional_features.extra_traffic_density,
                extended, if extended > 0 { "loaded" } else { "absent_stock_fallback" },
                self.sim.weekday, self.sim.is_public_holiday, self.sim.group_curves,
            );
        }
        self.after_step();
    }

    /// What follows the traffic's step (`TrafficSim::advance`, which may run elsewhere): the
    /// cars it took off the road go silent, and their pictures go back to the world at the
    /// next sync (`TrafficEvent::Retired`).
    pub fn after_step(&mut self) {
        for id in std::mem::take(&mut self.sim.retired) {
            self.orphan_sounds.extend(self.sounds.remove(&id));
            self.events.push(TrafficEvent::Retired { id });
        }
        self.write_table();
    }

    /// Refresh shared script inputs even while paused, and keep them for new vehicles.
    pub(crate) fn set_script_environment(&mut self, host: &omsi_sim::VehicleHost) {
        let environment = ScriptEnvironment {
            values: host.system_values(),
            wind: host.wind,
            street_cond: host.street_cond,
            snow_on_road: host.snow_on_road,
            standing_water: host.standing_water,
        };
        if !self.sim.mirror {
            for car in &mut self.sim.cars {
                let host = &mut car.vehicle.host;
                host.apply_ai_globals(&environment.values);
                environment.apply_road(host);
            }
        }
        self.script_environment = Some(environment);
    }

    /// Let go a car's sound set (it is stopped at the next audio update).
    pub(crate) fn drop_sounds(&mut self, id: u64) {
        self.orphan_sounds.extend(self.sounds.remove(&id));
    }
}
