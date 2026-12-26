use super::Settings;
use omsi_cfg::optional_features::{FEATURES, HELP, HOST_HELP};

#[test]
fn both_settings_writers_preserve_every_independent_switch_and_explicit_false() {
    for bits in 0..(1usize << FEATURES.len()) {
        let mut text = String::from("version=4\npassenger_effects_221=1\nboarding=walk\n");
        for (index, feature) in FEATURES.iter().enumerate() {
            text.push_str(&format!(
                "{}={}\n",
                feature.key,
                usize::from(bits & (1 << index) != 0)
            ));
        }
        let native = Settings::from_text(&text);
        let launcher = omsi_launcher_lib::settings_from_text_on(Some(&text), false);
        let native_saved = native.to_text();
        let launcher_saved = omsi_launcher_lib::settings_to_text(&launcher, Some(&text));
        let back_native = Settings::from_text(&launcher_saved);
        let back_launcher = omsi_launcher_lib::settings_from_text_on(Some(&native_saved), false);
        assert_eq!(back_native.boarding, "walk");
        for (index, feature) in FEATURES.iter().enumerate() {
            let enabled = bits & (1 << index) != 0;
            assert_eq!(
                native.optional_features.get(feature.key),
                Some(enabled),
                "native {}",
                feature.key
            );
            assert_eq!(
                launcher[feature.key].as_bool(),
                Some(enabled),
                "launcher {}",
                feature.key
            );
            assert_eq!(
                back_native.optional_features.get(feature.key),
                Some(enabled),
                "native restart {}",
                feature.key
            );
            assert_eq!(
                back_launcher[feature.key].as_bool(),
                Some(enabled),
                "launcher restart {}",
                feature.key
            );
            for saved in [&native_saved, &launcher_saved] {
                assert_eq!(
                    saved
                        .lines()
                        .filter(|line| line.starts_with(&format!("{}=", feature.key)))
                        .count(),
                    1
                );
                assert!(saved.contains(&format!("{}={}\n", feature.key, u8::from(enabled))));
            }
        }
    }
}

#[test]
fn upstream_passengers_start_enabled_and_preserve_later_opt_out() {
    for text in ["", "version=4\nweather_clothing=1\n"] {
        let native=Settings::from_text(text);
        let launcher=omsi_launcher_lib::settings_from_text_on(Some(text),false);
        assert!(native.passenger_hailing&&native.passenger_full_bus_reaction&&native.passenger_connections);
        assert_eq!(native.passenger_animation,"enhanced");
        assert!(!native.optional_features.weather_clothing);
        for key in ["passenger_hailing","passenger_full_bus_reaction","passenger_connections"] {assert_eq!(launcher[key],true);}
        assert_eq!(launcher["passenger_animation"],"enhanced");
        // The retired feature is deliberately absent from the launcher's
        // public contract. Legacy file lines are harmless, never re-enabled.
        assert!(launcher.get("weather_clothing").is_none());
        let saved = omsi_launcher_lib::settings_to_text(&launcher, Some(text));
        assert!(!Settings::from_text(&saved).optional_features.weather_clothing);
        for feature in FEATURES {
            assert_eq!(native.optional_features.get(feature.key),Some(true));
            assert_eq!(launcher[feature.key],true);
        }
        assert!(native.passenger_umbrellas);
        assert_eq!(launcher["passenger_umbrellas"],true);
    }
    let legacy_off="version=4\npassenger_hailing=0\npassenger_connections=0\npassenger_full_bus_reaction=0\npassenger_door_comments=0\n";
    let legacy_native=Settings::from_text(legacy_off);
    let legacy_launcher=omsi_launcher_lib::settings_from_text_on(Some(legacy_off),false);
    assert!(!legacy_native.passenger_hailing&&!legacy_native.passenger_connections&&!legacy_native.passenger_full_bus_reaction);
    assert!(!legacy_native.optional_features.passenger_door_comments);
    assert_eq!(legacy_launcher["passenger_hailing"],false);
    assert_eq!(legacy_launcher["passenger_door_comments"],false);
    let text="version=4\npassenger_features_0347=1\npassenger_animation=original\npassenger_hailing=0\npassenger_connections=0\npassenger_full_bus_reaction=0\nweather_clothing=1\n";
    let native=Settings::from_text(text);
    assert!(!native.passenger_hailing&&!native.passenger_full_bus_reaction&&!native.passenger_connections);
    assert_eq!(native.passenger_animation,"original");
    assert!(!native.optional_features.weather_clothing);
    let launcher=omsi_launcher_lib::settings_from_text_on(Some(&native.to_text()),false);
    let restored=Settings::from_text(&omsi_launcher_lib::settings_to_text(&launcher,Some(text)));
    assert_eq!(restored.passenger_animation,"original");
    assert!(!restored.passenger_hailing&&!restored.passenger_connections&&!restored.passenger_full_bus_reaction);
    // The writer receives the complete settings snapshot from the Launcher;
    // missing page fields use the underlying upstream file defaults.
    let fresh_page=omsi_launcher_lib::settings_from_text_on(None,false);
    let empty=Settings::from_text(&omsi_launcher_lib::settings_to_text(&fresh_page,None));
    assert!(empty.passenger_hailing&&empty.passenger_connections&&empty.passenger_full_bus_reaction);
    assert_eq!(empty.passenger_animation,"enhanced");
}

#[test]
fn all_bridge_features_start_enabled_but_manual_opt_out_remains_off() {
    for phone in [false, true] {
        let launcher=omsi_launcher_lib::settings_from_text_on(None,phone);
        for feature in FEATURES {
            assert_eq!(launcher[feature.key],true,"default launcher {}",feature.key);
            assert_eq!(Settings::from_text("").optional_features.get(feature.key),Some(true));
        }
        assert_eq!(launcher["passenger_umbrellas"],true);
        let mut off=String::from("version=4\npassenger_effects_221=1\npassenger_features_0347=1\n");
        // Individual opt-outs must not be reset on startup or by either writer.
        for feature in FEATURES {
            off.push_str(&format!("{}=0\n",feature.key));
        }
        off.push_str("passenger_umbrellas=0\npassenger_hailing=0\npassenger_full_bus_reaction=0\npassenger_connections=0\n");
        let native=Settings::from_text(&off);
        let launcher=omsi_launcher_lib::settings_from_text_on(Some(&off),phone);
        assert!(!native.passenger_umbrellas);
        for feature in FEATURES {
            assert_eq!(native.optional_features.get(feature.key),Some(false));
            assert_eq!(launcher[feature.key],false);
        }
        assert_eq!(launcher["passenger_umbrellas"],false);
        let again=Settings::from_text(&omsi_launcher_lib::settings_to_text(&launcher,Some(&off)));
        for feature in FEATURES {
            assert_eq!(again.optional_features.get(feature.key),Some(false));
        }
    }
}

#[test]
fn every_optional_control_and_help_has_catalog_text_in_all_supported_languages() {
    let keys = FEATURES.iter().map(|feature| feature.label).chain([
        HELP,
        HOST_HELP,
        "Passenger umbrellas",
        "Passengers react to full buses",
        "Passengers signal approaching buses",
        "Connection chance",
        "Probability for eligible transfers; default 20%",
        "Override ticket purchase chance",
        "Ticket purchase chance",
        "Default",
        "How passengers get their tickets",
        "No maps found.",
    ]);
    for key in keys {
        for &(_, _, locale, _, _) in omsi_cfg::lang::LANGUAGES {
            if locale == "en" {
                continue;
            }
            let native = crate::_rust_i18n_try_translate(locale, key)
                .unwrap_or_else(|| panic!("missing {locale}: {key}"));
            assert!(!native.trim().is_empty());
            assert_ne!(
                native.as_ref(),
                key,
                "English placeholder for {locale}: {key}"
            );
            let table = omsi_launcher_lib::i18n::table(crate::_LOCALES, locale);
            assert_eq!(
                table.get(key).map(String::as_str),
                Some(native.as_ref()),
                "different settings interfaces {locale}: {key}"
            );
        }
    }
}
