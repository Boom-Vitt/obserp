import { useEffect, useRef } from "react";
import { useFrame, useThree } from "@react-three/fiber";
import { CanvasTexture, LinearFilter, Sprite, SpriteMaterial, SRGBColorSpace } from "three";
import type { Vector3Tuple } from "three";
import { signStart } from "./label-layout";

/** Canvas pixels per screen pixel: sharp on a retina window. */
const DENSITY = 3;
/** The label's letters and plate on screen, in CSS pixels, whatever the zoom (the department buttons' look). */
const FONT = 16;
const PLATE = 34;

/** A name plate inside the 3D scene, centred just above `position`: one line, the same size on screen at any zoom. */
export function CanvasLabel({ title, position, insetRight = 0 }: { title: string; position: Vector3Tuple; insetRight?: number }) {
  const sprite = useRef<Sprite>(null);
  const width = useRef(0);
  const height = useRef(PLATE);
  const invalidate = useThree((state) => state.invalidate);
  useEffect(() => {
    const material = sprite.current?.material;
    if (!(material instanceof SpriteMaterial)) return;
    const canvas = document.createElement("canvas");
    const context = canvas.getContext("2d");
    if (!context) return;
    const font = `700 ${FONT * DENSITY}px "IBM Plex Sans Thai", system-ui, sans-serif`;
    let texture: CanvasTexture | undefined;
    const draw = () => {
      context.font = font;
      const { width: textWidth, actualBoundingBoxAscent: ascent, actualBoundingBoxDescent: descent } = context.measureText(title);
      const nextWidth = Math.ceil(textWidth) + 28 * DENSITY;
      const nextHeight = Math.max(PLATE * DENSITY, Math.ceil(ascent + descent) + 10 * DENSITY);
      if (canvas.width !== nextWidth || canvas.height !== nextHeight) {
        // WebGL allocates immutable storage when the texture is first uploaded.
        texture?.dispose();
        texture = undefined;
        canvas.width = nextWidth;
        canvas.height = nextHeight;
        context.font = font;
      } else {
        context.clearRect(0, 0, nextWidth, nextHeight);
      }
      context.beginPath();
      context.roundRect(DENSITY, DENSITY, canvas.width - 2 * DENSITY, canvas.height - 2 * DENSITY, canvas.height / 2);
      context.fillStyle = "#0b1222";
      context.fill();
      context.lineWidth = DENSITY;
      context.strokeStyle = "#e8b84b";
      context.stroke();
      // Use the drawn glyphs for the baseline. WKWebView needs explicit left alignment for Thai.
      context.textAlign = "left";
      context.fillStyle = "#f4efe4";
      context.fillText(title, signStart(canvas.width, textWidth), (canvas.height - ascent - descent) / 2 + ascent);
      if (texture) {
        texture.needsUpdate = true;
      } else {
        texture = new CanvasTexture(canvas);
        texture.colorSpace = SRGBColorSpace;
        texture.minFilter = LinearFilter;
        texture.generateMipmaps = false;
        if (!material.map) material.needsUpdate = true;
        material.map = texture;
      }
      width.current = nextWidth / DENSITY;
      height.current = nextHeight / DENSITY;
      invalidate();
    };
    draw();
    document.fonts.addEventListener("loadingdone", draw);
    void document.fonts.load(font, title).catch(() => undefined);
    return () => {
      document.fonts.removeEventListener("loadingdone", draw);
      if (material.map === texture) {
        material.map = null;
        material.needsUpdate = true;
      }
      texture?.dispose();
      canvas.width = 0;
      canvas.height = 0;
    };
  }, [title, invalidate]);
  // An orthographic camera's zoom is screen pixels per scene unit.
  useFrame(({ camera, size }) => {
    const sign = sprite.current;
    if (!sign || !width.current) return;
    // A full-width phone panel leaves only a gutter. Omit the plate if it cannot be read there.
    const scale = Math.min(1, (size.width - insetRight - 24) / width.current);
    sign.visible = scale >= 0.75;
    if (sign.visible) sign.scale.set(width.current * scale / camera.zoom, height.current * scale / camera.zoom, 1);
  });

  return (
    <sprite ref={sprite} position={position} center={[0.5, 0]} renderOrder={20}>
      <spriteMaterial transparent depthTest={false} />
    </sprite>
  );
}
