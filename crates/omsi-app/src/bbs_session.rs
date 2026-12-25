//! Host-only BBS integration for a managed dedicated server.
//! The transport never reads game packets. Only the game receives player commands.
use omsi_net::LanSession;
use std::{
    collections::HashMap,
    path::PathBuf,
    time::{Duration, Instant},
};

struct Duty {
    plugin: String,
    request: String,
    arg: String,
    sent: Instant,
}

#[derive(Default)]
pub(super) struct Managed {
    roster: Option<PathBuf>,
    last: Vec<u16>,
    next: Option<Instant>,
    duties: HashMap<u32, Duty>,
}

impl Managed {
    pub(super) fn new() -> Self {
        let roster = std::env::var_os("BBS_MANAGED_PORTS_FILE")
            .map(PathBuf::from)
            .filter(|p| p.is_absolute())
            .map(|mut p| {
                p.as_mut_os_string().push(".peers");
                p
            });
        Self { roster, ..Self::default() }
    }

    // The Go supervisor only needs to distinguish admitted loopback transports
    // from connections still subject to its short handshake deadline.
    pub(super) fn update(&mut self, session: &LanSession) {
        let Some(path) = &self.roster else { return };
        let now = Instant::now();
        if self.next.is_some_and(|next| next > now) {
            return;
        }
        self.next = Some(now + Duration::from_millis(300));
        self.duties.retain(|id, duty| {
            now.duration_since(duty.sent) < Duration::from_secs(90)
                && session.peers().any(|peer| peer.pose.id == *id)
        });
        let mut ports: Vec<_> = session.peers()
            .filter_map(|p| p.addr)
            .filter(|addr| addr.ip().is_loopback())
            .map(|addr| addr.port()).collect();
        ports.sort_unstable();
        ports.dedup();
        if self.last == ports { return; }
        let mut record = std::process::id().to_string();
        for port in &ports {
            record.push(' ');
            record.push_str(&port.to_string());
        }
        let tmp = path.with_extension("peers.new");
        if std::fs::write(&tmp, record).and_then(|_| std::fs::rename(&tmp, path)).is_ok() {
            self.last = ports;
        }
    }

    // "from" comes from LanSession::take_commands, never from the request body.
    // A driver can only ask for their own next trip. Native admin replies keep
    // going to the server console as well as to this driver's companion.
    pub(super) fn receive(&mut self, session: &mut LanSession, from: u32, text: &str) -> bool {
        if self.roster.is_none() || from <= 1 { return false; }
        if let Some(entry) = self.duties.get(&from) {
            let result = if text.strip_prefix("duty-ok ") == Some(entry.arg.as_str()) {
                Some(format!("done {}", entry.request))
            } else if text.starts_with("duty-no ") {
                Some(format!("no {} Native client rejected the duty", entry.request))
            } else {
                None
            };
            if let Some(result) = result {
                session.command(from, &format!("plugin {} {result}", entry.plugin));
                return false;
            }
        }
        let Some(rest) = text.strip_prefix("plugin ") else { return false; };
        let Some((plugin, request)) = rest.split_once(' ') else { return false; };
        if !plugin.strip_prefix("bbs_next_trip_").is_some_and(|id| lower_hex(id,16)) {
            return false;
        }
        if request == "hello" {
            session.command(from, &format!("plugin {plugin} ready"));
            return true;
        }
        let Some((id, arg)) = duty(request) else { return true; };
        if let Some(previous) = self.duties.get(&from) {
            if previous.request == id && (previous.arg != arg || previous.plugin != plugin) {
                session.command(from, &format!("plugin {plugin} no {id} Request identity conflict"));
                return true;
            }
            if previous.sent.elapsed() < Duration::from_secs(2) { return true; }
        }
        session.command(from, &format!("duty {arg}"));
        self.duties.insert(from, Duty {
            plugin: plugin.into(), request: id.into(), arg, sent: Instant::now()
        });
        true
    }
}

fn lower_hex(text: &str, n: usize) -> bool {
    text.len()==n && text.bytes().all(|c| c.is_ascii_digit() || matches!(c,b'a'..=b'f'))
}

fn duty(request: &str) -> Option<(&str, String)> {
    if request.len()>120 || request.chars().any(|c| c=='|' || c.is_control()) {return None;}
    let (id, arg) = request.strip_prefix("take ")?.split_once(' ')?;
    let (seq, suffix) = id.split_once('_')?;
    if seq.is_empty() || !seq.bytes().all(|c| c.is_ascii_digit()) || !lower_hex(suffix,8) {
        return None;
    }
    let (line, tour, trip, stop) = omsi_lan::admin::parse_duty(arg)?;
    if trip>10000 || stop>10000 || [&line,&tour].iter().any(|s| s.trim().is_empty() || s.chars().count()>64) {
        return None;
    }
    let canonical = omsi_lan::admin::duty_arg(&line,&tour,trip,stop);
    (canonical == arg).then_some((id, canonical))
}

#[test]
fn bbs_next_trip_is_scoped_to_the_sender() {
    let ok = "take 4820_12ab34cd 3302A Centro%20BH 2 0";
    assert_eq!(duty(ok).unwrap().1, "3302A Centro%20BH 2 0");
    for extra in [" 7","|admin","\n"] {
        assert!(duty(&format!("{ok}{extra}")).is_none());
    }
    assert!(duty("take 4820_12ab34cd 3302A Centro 10001 0").is_none());
    assert!(duty("take unknown 3302A Centro 2 0").is_none());
}
