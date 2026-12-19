// Keep the controller preview in step with omsi-input's pedal and dead-zone mapping.
const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));
const names = {
  throttle: ['throttle', 'gas'],
  brake: ['brake'],
  clutch: ['clutch'],
  throttlebrake: ['throttlebrake'],
};

export function pedalZone(spec, axis, fallback = 0) {
  let value = Number.isFinite(Number(fallback)) ? clamp(Number(fallback), 0, 0.3) : 0;
  for (const part of String(spec || '').split(';')) {
    const [key, raw] = part.split('=');
    if (!names[axis]?.includes(key.trim().toLowerCase()) || !raw?.trim()) continue;
    const parsed = Number(raw.trim().replace(',', '.'));
    if (Number.isFinite(parsed)) value = clamp(parsed, 0, 0.3);
  }
  return value;
}

export function withPedalZone(spec, axis, value) {
  if (!names[axis]) return spec;
  const parts = String(spec || '').split(';').filter(part =>
    part.trim() && !names[axis].includes(part.split('=')[0].trim().toLowerCase()));
  if (value != null && Number.isFinite(value)) parts.push(axis + '=' + Math.round(clamp(value, 0, 0.3) * 100) / 100);
  return parts.join(';');
}

export function pedalCurve(value, strength = 1) {
  const g = Number(strength);
  return Math.pow(clamp(value, 0, 1), 1 / (Number.isFinite(g) && g > 0 ? clamp(g, 0.25, 4) : 1));
}

export function brakeRequest(value, intensity = 1) {
  const scale = Number(intensity);
  return clamp(value * (Number.isFinite(scale) ? clamp(scale, 0.25, 2) : 1), 0, 1);
}

export function previewPedal(value, fn, settings = {}) {
  const axis = ({1: 'throttle', 2: 'brake', 3: 'clutch', 4: 'throttlebrake'})[fn];
  if (!axis) return value;
  const dz = pedalZone(settings.ctrl_deadzone_axes, axis, settings.ctrl_deadzone);
  if (fn === 4) {
    const v = value * 2 - 1;
    const magnitude = Math.max(0, Math.abs(v) - dz) / (1 - dz);
    const response = pedalCurve(magnitude, settings[v < 0 ? 'pedal_brake' : 'pedal_throttle'] ?? 1);
    return v < 0 ? -brakeRequest(response, settings.brake_intensity ?? 1) : Math.sign(v) * response;
  }
  const v = clamp((value - dz) / (1 - dz), 0, 1);
  const ends = v >= 0.96 ? 1 : v <= 0.02 ? 0 : v;
  const response = pedalCurve(ends, settings['pedal_' + axis] ?? 1);
  return fn === 2 ? brakeRequest(response, settings.brake_intensity ?? 1) : response;
}
