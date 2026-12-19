//! The pedals as the settings shape them.

/// A pedal's last few per cent of travel are its end: a wheel's pedal on the floor reads
/// 0.93..0.99, and the scripts ask for the ends exactly - the LiAZ/PAZ gearboxes put a gear
/// in only at `(L.L.clutch) 1 =` and part the engine from the wheels only above 0.95, so a
/// clutch held down to the floor still dragged and the engine died at every stop.
pub fn pedal_ends(v: f32) -> f32 {
    if v >= 0.96 {
        1.0
    } else if v <= 0.02 {
        0.0
    } else {
        v
    }
}

/// A pedal as the settings shape it: `v` 0..1 through the response curve of `strength`.
pub fn pedal_curve(v: f32, strength: f32) -> f32 {
    let g = if strength.is_finite() { strength.clamp(0.25, 4.0) } else { 1.0 };
    v.clamp(0.0, 1.0).powf(1.0 / g)
}

/// A default gamepad trigger, with an optional pedal-specific dead zone.
pub fn trigger_curve(v: f32, strength: f32, dead_zone: Option<f32>) -> f32 {
    let v = v.clamp(0.0, 1.0);
    let v = dead_zone.map_or(v, |dz| {
        let dz = dz.clamp(0.0, 0.3);
        ((v - dz).max(0.0) / (1.0 - dz)).min(1.0)
    });
    pedal_curve(v, strength)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn pedal_response_is_progressive_and_keeps_both_endpoints() {
        for strength in [0.25, 0.5, 1.0, 2.0, 4.0] {
            assert_eq!(pedal_curve(pedal_ends(0.02), strength), 0.0);
            assert_eq!(pedal_curve(pedal_ends(0.96), strength), 1.0);
            let mut previous = 0.0;
            for step in 0..=100 {
                let value = pedal_curve(step as f32 / 100.0, strength);
                assert!(value >= previous && value <= 1.0);
                previous = value;
            }
        }
        assert_eq!(pedal_curve(0.5, 0.5), 0.25);
        assert_eq!(pedal_curve(0.5, 1.0), 0.5);
        assert!(pedal_curve(0.5, 2.0) > 0.5);
        assert_eq!(pedal_curve(0.5, f32::NAN), 0.5);
    }

    #[test]
    fn explicit_trigger_dead_zone_does_not_change_the_legacy_default() {
        assert_eq!(trigger_curve(0.15, 1.0, None), 0.15);
        assert_eq!(trigger_curve(0.15, 1.0, Some(0.2)), 0.0);
        assert_eq!(trigger_curve(1.0, 0.25, Some(0.3)), 1.0);
    }
}
