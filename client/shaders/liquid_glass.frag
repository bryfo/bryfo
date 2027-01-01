#version 460 core
// Bryfo Liquid Glass optical backdrop shader for Flutter Impeller
// (`ui.ImageFilter.shader`).
//
// License: MIT (Bryfo). Tuned optical glass constants inspired by MIT
// bilalgursen/liquid-glass, calibrated so `frosted` remains restrained
// macOS Tahoe / iOS 26 quality.
//
// Exact Dart uniform float indices (must match `liquid_glass_shader.dart`):
//   floats 0, 1 : uniform vec2  uSize       (filled by Flutter ImageFilter)
//   float  2    : uniform float uRadius     (corner radius in logical/device px)
//   float  3    : uniform float uDark       (0.0 = light, 1.0 = dark)
//   float  4    : uniform float uMode       (0.0 = frosted, 1.0 = hybrid, 2.0 = liquid)
//   float  5    : uniform float uTintR      (0.0..1.0)
//   float  6    : uniform float uTintG      (0.0..1.0)
//   float  7    : uniform float uTintB      (0.0..1.0)
//   float  8    : uniform float uTintAlpha  (0.0 = neutral clear glass, >0 = tinted)
//   sampler 0   : uniform sampler2D uTexture (live backdrop from ImageFilter.shader)

#include <flutter/runtime_effect.glsl>

uniform vec2 uSize;
uniform float uRadius;
uniform float uDark;
uniform float uMode;
uniform float uTintR;
uniform float uTintG;
uniform float uTintB;
uniform float uTintAlpha;

uniform sampler2D uTexture;

out vec4 fragColor;

float sdRoundedBox(vec2 p, vec2 b, float r) {
  vec2 q = abs(p) - b + vec2(r);
  return min(max(q.x, q.y), 0.0) + length(max(q, 0.0)) - r;
}

vec2 roundedBoxGrad(vec2 p, vec2 b, float r) {
  vec2 s = sign(p);
  vec2 a = abs(p);
  vec2 q = a - b + vec2(r);
  if (q.x > 0.0 && q.y > 0.0) {
    float len = max(length(q), 0.0001);
    return s * (q / len);
  }
  return q.x > q.y ? vec2(s.x, 0.0) : vec2(0.0, s.y);
}

vec2 sampleUv(vec2 px, vec2 safeSize) {
  vec2 uv = clamp(px / safeSize, vec2(0.001), vec2(0.999));
#ifdef IMPELLER_TARGET_OPENGLES
  uv.y = 1.0 - uv.y;
#endif
  return uv;
}

vec3 sampleBackdropRgb(vec2 px, vec2 safeSize) {
  vec4 s = texture(uTexture, sampleUv(px, safeSize));
  float a = max(s.a, 0.0001);
  return s.rgb / a;
}

// Fast 9-tap circular Gaussian/Poisson frost kernel for rock-solid 120Hz.
vec3 sampleFrosted(vec2 centerPx, vec2 safeSize, float blurPx) {
  if (blurPx < 0.25) {
    return sampleBackdropRgb(centerPx, safeSize);
  }
  vec2 o1 = vec2(blurPx * 0.65, 0.0);
  vec2 o2 = vec2(0.0, blurPx * 0.65);
  vec2 d1 = vec2(blurPx * 0.78, blurPx * 0.78);
  vec2 d2 = vec2(-blurPx * 0.78, blurPx * 0.78);

  vec3 acc = sampleBackdropRgb(centerPx, safeSize) * 0.22;
  acc += sampleBackdropRgb(centerPx + o1, safeSize) * 0.11;
  acc += sampleBackdropRgb(centerPx - o1, safeSize) * 0.11;
  acc += sampleBackdropRgb(centerPx + o2, safeSize) * 0.11;
  acc += sampleBackdropRgb(centerPx - o2, safeSize) * 0.11;
  acc += sampleBackdropRgb(centerPx + d1, safeSize) * 0.085;
  acc += sampleBackdropRgb(centerPx - d1, safeSize) * 0.085;
  acc += sampleBackdropRgb(centerPx + d2, safeSize) * 0.085;
  acc += sampleBackdropRgb(centerPx - d2, safeSize) * 0.085;
  return acc;
}

float luminance(vec3 c) {
  return dot(c, vec3(0.2126, 0.7152, 0.0722));
}

void main() {
  vec2 safeSize = max(uSize, vec2(1.0));
  vec2 fragPos = FlutterFragCoord().xy;
  vec2 halfSize = safeSize * 0.5;
  vec2 p = fragPos - halfSize;

  float radius = clamp(uRadius, 0.0, min(halfSize.x, halfSize.y));
  float d = sdRoundedBox(p, halfSize, radius);

  vec4 rawBase = texture(uTexture, sampleUv(fragPos, safeSize));
  float baseAlpha = max(rawBase.a, 0.0001);

  // Smooth AA mask inside the rounded-rect silhouette.
  // Single exit path avoids Windows shader compiler issues (flutter#190809).
  float edgeMask = 1.0 - smoothstep(-0.75, 0.75, d);
  vec4 outColor = rawBase;

  if (edgeMask > 0.001) {
    // Smooth optical mode weights: 0.0 frosted -> 1.0 hybrid -> 2.0 liquid.
    float m = clamp(uMode, 0.0, 2.0);
    float wHybrid = clamp(m, 0.0, 1.0);
    float wLiquid = clamp(m - 1.0, 0.0, 1.0);

    // Restrained optical constants.
    float blurPx = mix(mix(8.5, 5.5, wHybrid), 2.8, wLiquid);
    float refractAmt = mix(mix(0.14, 0.44, wHybrid), 0.85, wLiquid);
    float splitAmt = mix(mix(0.0, 0.10, wHybrid), 0.18, wLiquid);
    float rimStrength = mix(mix(0.28, 0.40, wHybrid), 0.52, wLiquid);
    float sheenStrength = mix(mix(0.08, 0.06, wHybrid), 0.04, wLiquid);

    // Bezel lens refraction near perimeter.
    float edgeDist = max(-d, 0.0);
    float bezel = clamp(min(halfSize.x, halfSize.y) * 0.42, 8.0, 26.0);
    float bezelT = clamp(1.0 - edgeDist / bezel, 0.0, 1.0);
    vec2 n = roundedBoxGrad(p, halfSize, radius);
    float lensFactor = pow(bezelT, 2.2);
    vec2 refractOffset = -n * lensFactor * refractAmt * bezel * 0.24;
    vec2 samplePos = fragPos + refractOffset;

    vec3 glassRgb = sampleFrosted(samplePos, safeSize, blurPx);

    // Subtle RGB chromatic dispersion inside the bezel only in hybrid/liquid.
    if (splitAmt > 0.001 && bezelT > 0.01) {
      vec2 disp = n * lensFactor * splitAmt * 5.0;
      float rCh = sampleBackdropRgb(samplePos + disp, safeSize).r;
      float bCh = sampleBackdropRgb(samplePos - disp, safeSize).b;
      float dispMix = clamp(bezelT * 0.55, 0.0, 0.45);
      glassRgb.r = mix(glassRgb.r, rCh, dispMix);
      glassRgb.b = mix(glassRgb.b, bCh, dispMix);
    }

    // Optical tone curve + subtle saturation lift.
    float isDark = clamp(uDark, 0.0, 1.0);
    float luma = luminance(glassRgb);
    float sat = mix(1.12, 1.20, isDark);
    glassRgb = mix(vec3(luma), glassRgb, sat);

    float lift = mix(0.06, 0.03, isDark);
    float gain = mix(0.95, 0.88, isDark);
    float curve = mix(0.05, 0.08, isDark);
    float toneLuma = lift + luma * (gain - curve * luma);
    vec3 toned = glassRgb * (toneLuma / max(luma, 0.001));
    glassRgb = mix(glassRgb, toned, 0.58);

    // Neutral frosted milk/graphite veil for calm readability.
    vec3 veilColor = mix(vec3(0.985, 0.99, 1.0), vec3(0.085, 0.095, 0.125), isDark);
    float veilMix = mix(mix(0.32, 0.20, wHybrid), 0.10, wLiquid);
    veilMix = mix(veilMix, veilMix * 0.72, isDark);
    glassRgb = mix(glassRgb, veilColor, veilMix);

    // Optional semantic tint (e.g., primary compose button).
    float tintA = clamp(uTintAlpha, 0.0, 1.0);
    if (tintA > 0.001) {
      vec3 tintColor = vec3(uTintR, uTintG, uTintB);
      glassRgb = mix(glassRgb, tintColor, tintA);
    }

    // Soft inner top sheen.
    float topGrad = clamp(1.0 - (fragPos.y / safeSize.y), 0.0, 1.0);
    float sheen = pow(topGrad, 1.8) * sheenStrength * mix(1.0, 0.55, isDark);
    glassRgb += vec3(sheen);

    // Apple-style top-left / bottom-right Fresnel specular rim highlight.
    float rimBand = 1.0 - smoothstep(0.0, 2.2, edgeDist);
    vec2 lightDir = normalize(vec2(-0.7071, -0.7071));
    float ndl = dot(n, lightDir);
    float specular = (pow(clamp(ndl, 0.0, 1.0), 1.6) * 0.85 +
                      pow(clamp(-ndl, 0.0, 1.0), 2.4) * 0.28) * rimBand;
    float shine = specular * rimStrength * mix(1.0, 0.72, isDark);
    glassRgb += vec3(shine);

    // Ultra-fine contrast hairline perimeter.
    float hairline = 1.0 - smoothstep(0.0, 1.15, edgeDist);
    vec3 hairlineColor = mix(vec3(1.0), vec3(0.88, 0.92, 1.0), isDark);
    float hairlineAlpha = mix(0.34, 0.14, isDark) * hairline;
    glassRgb = mix(glassRgb, hairlineColor, hairlineAlpha);

    glassRgb = clamp(glassRgb, 0.0, 1.0);

    // Preserve Impeller premultiplied alpha contract.
    vec3 premulGlass = glassRgb * baseAlpha;
    outColor = vec4(mix(rawBase.rgb, premulGlass, edgeMask), rawBase.a);
  }

  fragColor = outColor;
}
