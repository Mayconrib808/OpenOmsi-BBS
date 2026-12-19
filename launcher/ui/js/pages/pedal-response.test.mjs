import test from 'node:test';
import assert from 'node:assert/strict';
import { pedalCurve, pedalZone, previewPedal, withPedalZone } from './pedal-response.mjs';

test('softening the brake preserves rest and full travel', () => {
  for (const strength of [0.25, 0.5, 1, 2, 4]) {
    assert.equal(previewPedal(0, 2, { pedal_brake: strength }), 0);
    assert.equal(previewPedal(0.96, 2, { pedal_brake: strength }), 1);
  }
  assert.equal(pedalCurve(0.5, 0.5), 0.25);
  assert.equal(previewPedal(0.5, 2, { pedal_brake: 0.5 }), 0.25);
  assert.equal(previewPedal(0.5, 3, { pedal_clutch: 0.5 }), 0.25);
  assert.equal(previewPedal(0.5, 1, { pedal_brake: 0.5 }), 0.5);
});
test('each pedal keeps its own dead zone and other entries survive edits', () => {
  const spec = withPedalZone('gas=0.03;brake=0.15;future=xyz', 'throttle', 0.1);
  assert.equal(pedalZone(spec, 'throttle'), 0.1);
  assert.equal(pedalZone(spec, 'brake'), 0.15);
  assert.ok(spec.includes('future=xyz'));
  assert.equal(pedalZone(withPedalZone(spec, 'throttle', null), 'throttle', 0.02), 0.02);
  assert.equal(previewPedal(0.09, 1, { ctrl_deadzone_axes: spec }), 0);
  assert.equal(previewPedal(0.15, 2, { ctrl_deadzone_axes: spec }), 0);
  assert.equal(previewPedal(1, 2, { ctrl_deadzone_axes: spec }), 1);
});
test('a combined axis keeps independent brake and throttle strength', () => {
  assert.equal(previewPedal(0.75, 4, { pedal_throttle: 0.5 }), 0.25);
  assert.equal(previewPedal(0.25, 4, { pedal_brake: 0.5 }), -0.25);
  assert.equal(previewPedal(0.5, 4, {}), 0);
});

test('braking intensity is independent of the pedal curve and changes max brake demand', () => {
  assert.equal(previewPedal(1, 2, { brake_intensity: 0.5 }), 0.5);
  assert.equal(previewPedal(0.5, 2, { pedal_brake: 0.5, brake_intensity: 0.5 }), 0.125);
  assert.equal(previewPedal(0.75, 2, { brake_intensity: 2 }), 1);
  assert.equal(previewPedal(1, 1, { brake_intensity: 0.5 }), 1);
  assert.equal(previewPedal(0, 4, { brake_intensity: 0.5 }), -0.5);
});
