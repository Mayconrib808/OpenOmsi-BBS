//! Exercise the real protocol-20 encrypted client against a BBS managed host.
//! This uses a synthetic world; no real player profile or licensed maps.
use omsi_net::{LanSession, Pose, WorldInfo, FLAG_VEHICLE, PROTOCOL};
use std::{net::SocketAddr, time::{Duration, Instant}};

fn main() {
    assert_eq!(PROTOCOL, 20);
    let port: u16 = std::env::args().nth(1).expect("gateway port").parse().expect("valid port");
    let addr = SocketAddr::from(([127, 0, 0, 1], port));
    let buses = ["Vehicles/PrivateAlice/private.bus", "Vehicles/PrivateBob/another.bus"];
    let mut clients = Vec::new();
    for (i, bus) in buses.iter().enumerate() {
        let name = format!("BBS test driver {i}");
        let world = WorldInfo { map: "maps/Test/global.cfg".into(), ..Default::default() };
        let client = LanSession::join_addr(vec![addr], None, &name, world).expect("client socket");
        let pose = Pose { name, bus: (*bus).into(), flags: FLAG_VEHICLE,
            length: 12.0, width: 2.5, height: 3.0, x: 20.0 * i as f64, ..Default::default() };
        clients.push((client, pose));
    }
    let start = Instant::now();
    let mut send_at = Instant::now();
    let mut ready = [false; 2];
    let mut validated = false;
    while start.elapsed() < Duration::from_secs(60) {
        let pair = clients.iter().enumerate().all(|(i, (c, _))| {
            c.connected && c.my_id > 1 && c.peers().any(|p|
                p.has_info && p.has_pose && p.pose.bus == buses[1-i] && p.pose.id > 1)
        });
        // Do not finish before the gateway's 20-second pre-admission lease has expired.
        // This catches lost private admission rosters, not merely initial connectivity.
        if !validated && pair && ready.iter().all(|x| *x) && start.elapsed() > Duration::from_secs(24) {
            validated = true;
            ready = [false; 2];
        }
        let send = send_at <= Instant::now();
        if send { send_at = Instant::now() + Duration::from_millis(800); }
        for (i, (c, pose)) in clients.iter_mut().enumerate() {
            c.tick(0.04, pose);
            let plugin = format!("bbs_next_trip_{:016x}", i + 1);
            if send && c.connected {
                c.command(1, &format!("plugin {plugin} hello"));
            }
            for (from, command) in c.take_commands() {
                if from == 1 && command == format!("plugin {plugin} ready") {
                    ready[i] = true;
                }
            }
        }
        if validated && pair && ready.iter().all(|x| *x) {
            for (c, _) in &clients { c.leave(); }
            println!("P20 connected: two drivers, private buses, encrypted BBS commands and persistent admission verified");
            return;
        }
        std::thread::sleep(Duration::from_millis(40));
    }
    panic!("P20 runtime did not verify both players and BBS command replies");
}
