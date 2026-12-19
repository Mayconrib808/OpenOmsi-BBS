#[test]
    fn passenger_animation_is_saved_and_restored() {
        // 2.2.2.3 first migration enables native 0.3.47 passenger behavior.
        assert_eq!(settings_from_text(None)["passenger_animation"], "enhanced");
        assert_eq!(settings_from_text(Some("version=2\npassenger_animation=original\n"))["passenger_animation"], "enhanced");
        assert_eq!(settings_from_text(Some("version=2\npassenger_animation=enhanced\n"))["passenger_animation"], "enhanced");
        assert_eq!(settings_from_text(Some("version=3\npassenger_animation=enhanced\n"))["passenger_animation"], "enhanced");
        assert_eq!(settings_from_text(Some("version=4\npassenger_animation=enhanced\n"))["passenger_animation"], "enhanced");
        // The migration marker is written after activation; from then on explicit opt-outs survive.
        let opt_out = "version=4\npassenger_features_0347=1\npassenger_effects_221=1\npassenger_animation=original\n";
        assert_eq!(settings_from_text(Some(opt_out))["passenger_animation"], "original");
        let persisted = settings_to_text(&settings_from_text(Some(opt_out)), Some(opt_out));
        assert_eq!(settings_from_text(Some(&persisted))["passenger_animation"], "original");
        let mut settings = settings_from_text(None);
        settings["passenger_animation"] = json!("enhanced");
        let saved = settings_to_text(&settings, Some("passenger_animation=original\n"));
        assert_eq!(saved.lines().filter(|s| s.starts_with("passenger_animation=")).count(), 1);
        assert_eq!(settings_from_text(Some(&saved))["passenger_animation"], "enhanced");
        assert_eq!(settings_from_text(Some("version=4\npassenger_features_0347=1\npassenger_animation=unknown\n"))["passenger_animation"], "original");
        let old = "version=3\npassenger_animation=enhanced\n";
        let saved = settings_to_text(&settings_from_text(Some(old)), Some(old));
        assert_eq!(saved.lines().filter(|l| l.starts_with("version=")).collect::<Vec<_>>(), ["version=6"]);
        assert_eq!(settings_from_text(Some(&saved))["passenger_animation"], "enhanced");
    }

#[test]
fn photo_mode_is_saved_and_restored() {
    assert_eq!(settings_from_text(None)["photo_mode"], "simple");
    let mut settings = settings_from_text(None);
    settings["photo_mode"] = json!("advanced");
    let saved = settings_to_text(&settings, Some("photo_mode=simple\n"));
    assert_eq!(
        saved
            .lines()
            .filter(|s| s.starts_with("photo_mode="))
            .count(),
        1
    );
    assert_eq!(settings_from_text(Some(&saved))["photo_mode"], "advanced");
}

#[test]
fn brake_intensity_roundtrip_keeps_passenger_preferences() {
    let mut settings = settings_from_text(None);
    assert_eq!(settings["brake_intensity"], json!(1.0));
    settings["brake_intensity"] = json!(0.65);
    settings["passenger_hailing"] = json!(false);
    let saved = settings_to_text(&settings, None);
    assert_eq!(saved.lines().filter(|l| l.starts_with("brake_intensity=")).count(), 1);
    let restored = settings_from_text(Some(&saved));
    assert_eq!(restored["brake_intensity"], json!(0.65));
    assert_eq!(restored["passenger_hailing"], false);
    assert_eq!(settings_from_text(Some("brake_intensity=10\n"))["brake_intensity"], json!(2.0));
    assert_eq!(settings_from_text(Some("brake_intensity=NaN\n"))["brake_intensity"], json!(1.0));
}
