"""Port the BBS additions at the pinned v0.3.64 merge. Fail closed on source drift."""
from pathlib import Path
import re

RX = re.compile(r'^<<<<<<< [^\n]*\n(.*?)^\|{7} [^\n]*\n(.*?)^=======\n(.*?)^>>>>>>> [^\n]*\n', re.M|re.S)
files = [Path(f) for f in Path("overlap.txt").read_text().splitlines() if f.startswith(("crates/", "launcher/"))]
hunks = [(path,*h) for path in files for h in RX.findall(path.read_text(encoding="utf8"))]
assert len(hunks) == 72, len(hunks)

def lines(text, start=0, end=None):
    return ''.join(text.splitlines(keepends=True)[start:end])

def port(i,a,c):
    if i in (0,1,2,7,12,13,24,36,37,46,50,51,56,60,71):
        return a+c
    if i in (4,6,18,19,20,21,22,28,29,32,33,45,47,57,58,59,63):
        return a
    if i in (9,10,11,26,43,44,61,65,68):
        return c
    if i == 3: return c+a
    if i == 5: return lines(a,0,2)+lines(c,-1)
    if i == 8:
        return lines(c,0,2)+'''                match name {
                    "view_set_driver" => self.select_cabin_view(true),
                    "view_set_passenger" => self.select_cabin_view(false),
                    _ => self.view = "outside".into(),
                }
            }
'''+c[c.index('            "view_cinema"'):]
    if i == 14: return c+lines(a,-2)
    if i == 15: return lines(c,0,1)+a
    if i == 16: return a+lines(c,2,3)
    if i == 17: return c+lines(a,1,2)
    if i == 23:
        return lines(a,0,1)+lines(c,1,11)+lines(a,11,12)+lines(c,11,15)+lines(a,16,18)+lines(c,-1)
    if i == 25: return lines(c,0,-1)+a
    if i == 27:
        for key in ('passenger_connections','passenger_full_bus_reaction','passenger_hailing'):
            c=c.replace(key+': false',key+': true')
        c=c.replace('passenger_animation: "original".into()', 'passenger_animation: "enhanced".into()')
        return c.rstrip().removesuffix(' }')+', brake_intensity: 1.0, pedal_clutch: 1.0, '+a[a.index("optional_features: "):]
    if i == 30: return lines(a,0,2)+lines(c,-1)
    if i == 31: return '        text.push_str(&format!("passenger_hailing_requests={}\\n", self.passenger_hailing_requests as u8));\n'
    if i == 34: return a+lines(c,1)
    if i == 35: return lines(a,0,2)+lines(c,1)
    if i == 38: return lines(c,0,-1)+a
    if i == 39:
        return (a.split("// an avatar's face")[0]+lines(c,1,3)+lines(a,-2,-1)+
                lines(c,3).replace("skin_bones,","skin_bones, extra, wheelchair_hand_rest,"))
    if i == 40: return c.replace("if !face_now", "if extra.arm < 0.001 && !hail_active && !face_now")
    if i == 41: return a.split('        check_tpose')[0]+c
    if i == 42: return a+c.replace("if waved.", "if self.optional_features.ai_driver_wave && waved.")
    if i == 48: return a.replace("let open", "let mut open")+lines(c,-2)
    if i == 49: return lines(a,0,-1)+lines(c,1).replace('..SERVE_BEHIND_REACH)', '..SERVE_BEHIND_REACH.max(reach))')
    if i == 52: return c.replace("let stop_at = [","let response = self.response_stop(i);\n        let stop_at = [response,")
    if i == 53: return c.replace('("light", light),','("light", light), ("response",response),')
    if i == 54: return c+lines(a,1,6)
    if i == 55: return a+lines(c,0,1)
    if i == 62: return a+lines(c,3)
    if i == 64: return lines(a,0,-1)+c
    if i == 66: return a.replace("spawn_as(world, position, heading, state, chair)","spawn_dressed(world, position, heading, state, chair, true)")
    if i == 67: return c+lines(a,1)
    if i == 69: return a
    if i == 70: return a+lines(c,1)
    raise AssertionError(i)

for i,(path,a,base,c) in enumerate(hunks):
    text=path.read_text(encoding="utf8")
    m=RX.search(text)
    assert m and m.groups()==(a,base,c), (i,path)
    path.write_text(text[:m.start()]+port(i,a,c)+text[m.end():],encoding="utf8")

def edit(name,before,after):
    path=Path("crates")/name
    text=path.read_text(encoding='utf8')
    assert text.count(before)==1, (path,before,text.count(before))
    path.write_text(text.replace(before,after),encoding='utf8')

app="omsi-app/src/"
core="omsi-launcher-core/src/"
sim="omsi-sim/src/"
edit(app+"app_impl/click.rs",'''        // in another player's bus: a passenger, whose clicks work nothing of it (they
        // went to the driver's game, which worked its switches for them)
        if self.view == "foot" && self.net.inside_remote.is_some() {
            return;
        }''','''        if self.coop_mouse(pressed) || self.net.coop.drive.owner_active() {
            return;
        }''')
edit(app+"on_foot.rs",lines(hunks[26][2],0,1),lines(hunks[26][1],0,3))
edit(app+"app_events/frame/driving.rs",'    p.sync_driver_hands(r, scene, dt, show_driver,', '''    if let Some(d) = p.driver.as_mut() {
        d.show_body_in_cab = cx.common.settings.body_in_cab;
    }
    p.sync_driver_hands(r, scene, dt, show_driver,''')
edit(app+"view_sync/people.rs","enhanced&&extra_config.umbrellas","self.enhanced_poses && self.extra_config.umbrellas")
edit(sim+"view_events.rs","hail_signal_enabled: self.visual_hailing,",'''hail_signal_enabled: self.visual_hailing && hail.is_none_or(|(bus, _, _, _)| {
                !self.resting_buses.contains(&bus) && self.signals_to(i, bus)
            }),''')

# The launcher moved its read/write contract from lib.rs into a typed table.
table=core+"settings/table.rs"
edit(table,'    loose_number("pedal_throttle", 1.0, 0.25, 4.0),','''    number("brake_intensity", 1.0, 0.25, 2.0),
    loose_number("pedal_clutch", 1.0, 0.25, 4.0),
    loose_number("pedal_throttle", 1.0, 0.25, 4.0),''')
edit(table,'    switch("passenger_connections", false),','''    number("wheelchair_spawn_percent", 3.0, 0.0, 100.0),
    switch("ticket_chance_enabled", false),
    number("ticket_chance_percent", -1.0, -1.0, 100.0),
    number("illegal_parking_frequency", 0.8, 0.0, 5.0),
    switch("passenger_umbrellas", true),
    text("passenger_hailing_maps", crate::passenger_defaults::MAPS),
    switch("passenger_connections", true),''')
for key in ('passenger_hailing','passenger_full_bus_reaction'):
    edit(table, f'switch("{key}", false)',f'switch("{key}", true)')
settings=core+"settings.rs"
edit(settings,'    let Some(text) = text else { return v };','''    v["passenger_animation"] = json!("enhanced");
    for feature in omsi_cfg::optional_features::FEATURES {
        v[feature.key] = json!(true);
    }
    let Some(text) = text else { return v };''')
edit(settings,'        let (key, x) = (setting_key(key), x.trim());','''        let (key, x) = (setting_key(key), x.trim());
        if omsi_cfg::optional_features::is_key(&key) {
            v[&key] = json!(words::on(x));
            continue;
        }''')
edit(settings,'    migrate(&mut v, version, phone);','''    migrate(&mut v, version, phone);
    if !text.lines().any(|s| s.trim()=="passenger_effects_221=1") {
        v["passenger_hailing_maps"] = json!(crate::passenger_defaults::migrate_maps(
            v["passenger_hailing_maps"].as_str().unwrap_or("")));
    }
    if !text.lines().any(|s| s.trim()=="passenger_features_0347=1") {
        v["passenger_animation"] = json!("enhanced");
    }''')
edit(settings,'    for line in old.unwrap_or("").lines() {','''    for feature in omsi_cfg::optional_features::FEATURES {
        let enabled = v[feature.key].as_bool().unwrap_or(true);
        let _ = writeln!(text, "{}={}", feature.key, u8::from(enabled));
    }
    let _ = writeln!(text, "passenger_effects_221=1\\npassenger_features_0347=1");
    if v["language"].as_str().is_some_and(|l|l.eq_ignore_ascii_case("PTB")) {
        let _ = writeln!(text, "ptbr_passenger_audio=1");
    }
    for line in old.unwrap_or("").lines() {''')
edit(settings,'let written = key == "version" || table::find(&key).is_some();','''let written = matches!(key.as_str(), "version"|"passenger_effects_221"|"passenger_features_0347"|"ptbr_passenger_audio")
            || table::find(&key).is_some() || omsi_cfg::optional_features::is_key(&key);''')

edit(app+'lib.rs','mod bcs_events;', 'mod bcs_events;\nmod bbs_session;')
edit(app+'offscreen.rs','    bcs_responses: crate::bcs_events::HostResponses,','    bbs_session: crate::bbs_session::Managed,\n    bcs_responses: crate::bcs_events::HostResponses,')
edit(app+'offscreen/setup.rs','            bcs_responses:crate::','            bbs_session: crate::bbs_session::Managed::new(),\n            bcs_responses:crate::')
edit(app+'offscreen/step.rs','            let mut commands=l.take_commands();','            self.bbs_session.update(l);\n            let mut commands=l.take_commands();')
edit(app+'offscreen/step.rs','                if bcs_responses.receive(l,from,&text)', '                if self.bbs_session.receive(l,from,&text) { continue; }\n                if bcs_responses.receive(l,from,&text)')

# Serialize the public top-to-bottom ordering independently of the ring's offset.
edit("omsi-script/src/vm.rs","self.stacks.st,self.stacks.reg","self.stacks.floats(),self.stacks.reg")
edit("omsi-script/src/vm.rs","self.stacks.st=data.0;", "self.stacks.ring=data.0; self.stacks.top=0;")
edit("omsi-script/src/vm.rs","impl Vm {\n    /// A handover",'''#[test]
fn coop_handover_preserves_ring_order() {
    let mut before = Vm::new();
    for n in 0..13 { before.stacks.push(n as f32); }
    let snapshot = before.export_handover();
    let mut after = Vm::new();
    after.stacks.push(-1.0);
    after.import_handover(&snapshot);
    assert_eq!(before.export_handover(), after.export_handover());
    for _ in 0..8 {assert_eq!(before.stacks.pop(), after.stacks.pop());}
}

impl Vm {
    /// A handover''')

# Update the build-time guard only after the pinned merge and wire revision checks.
import json
assert "pub const PROTOCOL: u32 = 20;" in Path("crates/omsi-net/src/lib.rs").read_text(encoding="utf8")
manifest = Path("ENGINE_BASE.json")
base = json.loads(manifest.read_text())
assert base["upstream_commit"] == "426053f53d7eee6cd670a175e8507aa4b2b0b5a4"
base.update(version="0.3.64",upstream_commit="4bddcf56df08bd199c616ae46aaee86933abdfba",upstream_tag="v0.3.64",protocol=20)
manifest.write_text(json.dumps(base,indent=2)+"\n")
build = Path("crates/omsi-platform/build.rs")
guard = build.read_text(encoding="utf8").replace("0.3.60.1","0.3.64").replace("P18","P20").replace("coop.18","coop.20").replace("protocol 18","protocol 20").replace('protocol\\": 18','protocol\\": 20')
assert 'protocol\\": 20' in guard
build.write_text(guard,encoding="utf8")

edit(sim+"ai_traffic/planning.rs", "ghost_blocked(i,&path,total,&ts.feet", "ghost_blocked(i,&path,(total,1.0),&ts.feet")
edit(sim+"people/pax/tests.rs","\n        base_variant: 0,\n","\n        base_variant: 0,\n        remote_seat: None,\n")
edit(sim+"people/bodies.rs","            base_variant: 1,", "            base_variant: 1,\n            remote_seat: None,")
edit(sim+"people/pax_task.rs", "was_near:false,near:true,clock_ms:", "was_near:false,near:true,out_of_reach:0.0,clock_ms:")
edit(sim+"people/mirror_boarding_tests.rs", "trip: Arc::new(DutyTrip {", "trip: Arc::new(DutyTrip {\n            previous_end: None, previous_terminus: None,")
for name in ("glazed_box","wiper_blades"):
    edit(sim+"vehicle/"+name+".rs","crate::vehicle::VehicleMesh {","crate::vehicle::VehicleMesh {\n                pick_geometry: Default::default(),")

# AutoAnnounce lives under omsi_sim::timetable_run as of 0.3.64.
edit(app+"lib.rs","mod auto_announce;\n","")
edit(app+"game_panels/dest_form.rs",'let form = DestForm {\n            route: "52"', 'let form = DestForm {\n            shared:false,\n            route: "52"')
edit(app+"app_events/frame/steps_tests.rs","    omsi_sim::vehicle::VehicleMesh {\n        def_index:", "    omsi_sim::vehicle::VehicleMesh {\n        pick_geometry: Default::default(),\n        def_index:")
edit(sim+"vehicle/damage/tests.rs","ty.meshes.push(VehicleMesh {", "ty.meshes.push(VehicleMesh {\n        pick_geometry: Default::default(),")
edit(app+"app_events/frame/interface.rs","        let passengers = self.coop_riders();\n        let menu_lines:", "        let menu_lines:")
edit(app+"traffic/setup.rs",'''        // (#1773: off, an early timetable bus waits at every stop, as in OMSI)
        sim.timed_waits_only = settings.ai_wait_timed_stops_only;
        sim.reaction_factor = settings.ai_reaction;
        sim.honk_factor = settings.ai_honk_factor;
        apply_settings(&mut sim, &crate::settings::Settings::load());''','''        sim.player_density_curve = crate::settings::Settings::traffic_density_curve();
        apply_settings(&mut sim, &settings);''')
pop=Path("crates/omsi-app/src/traffic/population.rs")
text=pop.read_text(encoding="utf8")
text=text.replace("let density = self.street_density();\n        let centers", "let centers")
text=text.replace("c.x, c.y, target, local_target","c.x, c.y, self.sim.target, local_target")
text=text.replace("optional_road_scale(&densities, lane_metres, extra);","optional_road_scale(&densities, lane_metres, extra, self.sim.spawn_radius) * self.sim.congestion_scale_at(center, self.sim.spawn_radius);")
text=text.replace("fn optional_road_scale(densities: &[f32], lane_metres: f32, enabled: bool)","fn optional_road_scale(densities: &[f32], lane_metres: f32, enabled: bool, radius: f64)")
text=text.replace("let original = road_scale(densities);","let original = road_scale(densities, radius);")
text=text.replace("use super::{optional_road_scale, road_scale};","use super::{optional_road_scale, road_scale, BASE_SPAWN_RADIUS};")
text=re.sub(r'optional_road_scale\(([^\n]*?), (true|false)\)',r'optional_road_scale(\1, \2, BASE_SPAWN_RADIUS)',text)
text=text.replace("road_scale(&densities)","road_scale(&densities, BASE_SPAWN_RADIUS)").replace("road_scale(&[1.0, 1.0])","road_scale(&[1.0, 1.0], BASE_SPAWN_RADIUS)")
pop.write_text(text,encoding="utf8")
edit(core+"passenger_animation_tests.rs",'["version=6"]','["version=7"]')

net=Path("crates/omsi-net/src/lib.rs")
text=net.read_text(encoding="utf8")
start=text.index("            if data[0] == world::WORLD_MAGIC {")
end=text.index("            if data[0] == wire::STATE_MAGIC {",start)
assert "self.checked_peer(id, from, PERSON_WORLD_RATE" in text[start:end]
net.write_text(text[:start]+"""            if data[0] == world::WORLD_MAGIC {
                self.on_world_datagram(&data, from, n);
                continue;
            }
"""+text[end:],encoding="utf8")
