import test from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_LIGHTBOX_TRANSFORM,
  LIGHTBOX_MAX_ZOOM,
  LIGHTBOX_MIN_ZOOM,
  clampLightboxScale,
  isDefaultLightboxTransform,
  normalizeRotationDeg,
  panLightbox,
  resetLightboxTransform,
  rotateLightbox,
  stepLightboxIndex,
  stepLightboxZoom,
  zoomLightboxAtPoint,
} from "../site/lightbox.ts";

test("clampLightboxScale and normalizeRotationDeg handle bounds and non-finite inputs", () => {
  assert.equal(clampLightboxScale(0.1), LIGHTBOX_MIN_ZOOM);
  assert.equal(clampLightboxScale(10), LIGHTBOX_MAX_ZOOM);
  assert.equal(clampLightboxScale(1.236), 1.24);
  assert.equal(clampLightboxScale(Number.NaN), 1);

  assert.equal(normalizeRotationDeg(0), 0);
  assert.equal(normalizeRotationDeg(-90), 270);
  assert.equal(normalizeRotationDeg(450), 90);
  assert.equal(normalizeRotationDeg(Number.POSITIVE_INFINITY), 0);
});

test("stepLightboxZoom follows discrete zoom steps and scales pan offset proportionally", () => {
  const initial = { scale: 1, offsetX: 10, offsetY: -20, rotation: 90 };
  const zoomedIn = stepLightboxZoom(initial, 1);
  assert.equal(zoomedIn.scale, 1.25);
  assert.equal(zoomedIn.offsetX, 13);
  assert.equal(zoomedIn.offsetY, -25);
  assert.equal(zoomedIn.rotation, 90);

  const zoomedOut = stepLightboxZoom(initial, -1);
  assert.equal(zoomedOut.scale, 0.75);
  assert.equal(zoomedOut.offsetX, 8);
  assert.equal(zoomedOut.offsetY, -15);

  const atMax = { ...DEFAULT_LIGHTBOX_TRANSFORM, scale: LIGHTBOX_MAX_ZOOM };
  assert.equal(stepLightboxZoom(atMax, 1), atMax);
  const atMin = { ...DEFAULT_LIGHTBOX_TRANSFORM, scale: LIGHTBOX_MIN_ZOOM };
  assert.equal(stepLightboxZoom(atMin, -1), atMin);
});

test("zoomLightboxAtPoint keeps cursor anchor stable while clamping scale", () => {
  const zoomed = zoomLightboxAtPoint(DEFAULT_LIGHTBOX_TRANSFORM, 2, 100, -50);
  assert.equal(zoomed.scale, 2);
  assert.equal(zoomed.offsetX, -100);
  assert.equal(zoomed.offsetY, 50);

  const unchanged = zoomLightboxAtPoint(zoomed, 2, 20, 20);
  assert.equal(unchanged, zoomed);
});

test("rotateLightbox, panLightbox, resetLightboxTransform, and isDefaultLightboxTransform", () => {
  assert.equal(isDefaultLightboxTransform(DEFAULT_LIGHTBOX_TRANSFORM), true);

  const rotated = rotateLightbox(DEFAULT_LIGHTBOX_TRANSFORM, 90);
  assert.equal(rotated.rotation, 90);
  assert.equal(isDefaultLightboxTransform(rotated), false);

  const panned = panLightbox(rotated, 15.4, -24.6);
  assert.equal(panned.offsetX, 15);
  assert.equal(panned.offsetY, -25);

  const reset = resetLightboxTransform();
  assert.deepEqual(reset, DEFAULT_LIGHTBOX_TRANSFORM);
  assert.equal(isDefaultLightboxTransform(reset), true);
});

test("stepLightboxIndex clamps navigation to valid page image bounds", () => {
  assert.equal(stepLightboxIndex(0, 0, 1), 0);
  assert.equal(stepLightboxIndex(0, 3, -1), 0);
  assert.equal(stepLightboxIndex(0, 3, 1), 1);
  assert.equal(stepLightboxIndex(1, 3, 1), 2);
  assert.equal(stepLightboxIndex(2, 3, 1), 2);
  assert.equal(stepLightboxIndex(2, 3, -1), 1);
});
