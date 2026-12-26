//! Regression tests for the optional single-player passenger connections setting.
use super::Settings;

#[test]
fn defaults_enabled_but_legacy_and_current_opt_outs_are_preserved() {
    assert!(Settings::phone().passenger_connections);
    assert!(Settings::desktop().passenger_connections);
    for (src, expected) in [
        ("", true),
        ("version=1\n", true),
        ("passenger_connections=0\n", false),
        ("version=4\npassenger_connections=0\n", false),
        ("passenger_features_0347=1\npassenger_connections=0\n", false),
        ("passenger_features_0347=1\npassenger_connections=1\n", true),
    ] {
        let settings = Settings::from_text(src);
        assert_eq!(settings.passenger_connections, expected, "native {src:?}");
        assert_eq!(settings.passenger_transfer_percent, 20.0);
        for phone in [false, true] {
            let launcher = omsi_launcher_lib::settings_from_text_on(Some(src), phone);
            assert_eq!(launcher["passenger_connections"], expected, "launcher {src:?}");
            let saved = omsi_launcher_lib::settings_to_text(&launcher, Some(src));
            assert_eq!(
                Settings::from_text(&saved).passenger_connections,
                expected,
                "launcher save {src:?}"
            );
        }
    }
}

#[test]
fn chance_clamps_and_never_implicitly_enables() {
    for (input, expected) in [
        ("0", 0.0),
        ("20", 20.0),
        ("100", 100.0),
        ("999", 100.0),
        ("-10", 0.0),
        ("nan", 20.0),
    ] {
        let s = Settings::from_text(&format!("passenger_features_0347=1\npassenger_connections=0\npassenger_transfer_percent={input}\n"));
        assert_eq!(s.passenger_transfer_percent, expected);
        assert!(!s.passenger_connections);
    }
}

#[test]
fn both_settings_writers_preserve_optional_preference_and_chance() {
    let key = "passenger_connections";
    for phone in [false, true] {
        assert_eq!(
            omsi_launcher_lib::settings_from_text_on(None, phone)[key],
            true
        );
        for on in [false, true, false] {
            let mut settings = Settings::default();
            settings.passenger_connections = on;
            settings.passenger_transfer_percent = 100.0;
            let native = settings.to_text();
            let mut launcher = omsi_launcher_lib::settings_from_text_on(Some(&native), phone);
            assert_eq!(launcher[key], on);
            assert_eq!(launcher["passenger_transfer_percent"], 100.0);
            launcher["passenger_transfer_percent"] = serde_json::json!(20.0);
            let text = omsi_launcher_lib::settings_to_text(&launcher, Some(&native));
            let restored = Settings::from_text(&text);
            assert_eq!(restored.passenger_connections, on);
            assert_eq!(restored.passenger_transfer_percent, 20.0);
            assert_eq!(
                text.lines()
                    .filter(|line| line.starts_with(&format!("{key}=")))
                    .count(),
                1
            );
        }
    }
}

#[test]
fn all_passenger_options_remain_independent_across_both_writers() {
    for phone in [false, true] {
        for bits in 0..8 {
            let original = Settings {
                passenger_hailing: bits & 1 != 0,
                passenger_full_bus_reaction: bits & 2 != 0,
                passenger_connections: bits & 4 != 0,
                passenger_transfer_percent: 35.0,
                ..Default::default()
            };
            let native = original.to_text();
            let launcher = omsi_launcher_lib::settings_from_text_on(Some(&native), phone);
            let text = omsi_launcher_lib::settings_to_text(&launcher, Some(&native));
            let restored = Settings::from_text(&text);
            assert_eq!(restored.passenger_hailing, original.passenger_hailing);
            assert_eq!(
                restored.passenger_full_bus_reaction,
                original.passenger_full_bus_reaction
            );
            assert_eq!(
                restored.passenger_connections,
                original.passenger_connections
            );
            assert_eq!(restored.passenger_transfer_percent, 35.0);
            for key in [
                "passenger_hailing",
                "passenger_full_bus_reaction",
                "passenger_connections",
                "passenger_transfer_percent",
            ] {
                assert_eq!(
                    text.lines()
                        .filter(|line| line.starts_with(&format!("{key}=")))
                        .count(),
                    1
                );
            }
        }
    }
}
