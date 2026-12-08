"use client";
import { useEffect, useRef } from "react";

// A glow at the top of the first screen drawn as ordered-dithered square dots,
// after Magic UI's Dither (magicui.design), written here as one small WebGL
// shader so the site needs no Tailwind or extra package. A soft brightness
// field (a glow from the top centre, stirred by slow noise) is compared with
// an 8x8 Bayer matrix per cell, and lit cells become dots in the fox's
// oranges. It runs at up to 30 frames a second, pauses while off screen or in
// a hidden tab, and draws one still frame under prefers-reduced-motion.
// Without WebGL the canvas stays empty and the page is plain. Place it first
// inside a <main> that fennec.css positions (.hero-bg); it is decorative.

const vertex = `attribute vec2 p;void main(){gl_Position=vec4(p,0.,1.);}`;

const fragment = `precision mediump float;
uniform vec2 uSize;uniform float uTime;uniform float uDot;
float bayer2(vec2 a){a=floor(a);return fract(a.x*.5+a.y*a.y*.75);}
float bayer4(vec2 a){return bayer2(.5*a)*.25+bayer2(a);}
float bayer8(vec2 a){return bayer4(.5*a)*.25+bayer2(a);}
float hash(vec2 p){return fract(sin(dot(p,vec2(127.1,311.7)))*43758.5453);}
float noise(vec2 p){vec2 i=floor(p),f=fract(p);f=f*f*(3.-2.*f);
  return mix(mix(hash(i),hash(i+vec2(1,0)),f.x),mix(hash(i+vec2(0,1)),hash(i+vec2(1,1)),f.x),f.y);}
float fbm(vec2 p){float v=0.,a=.5;for(int i=0;i<4;i++){v+=a*noise(p);p*=2.;a*=.5;}return v;}
void main(){
  vec2 cell=floor(gl_FragCoord.xy/uDot);
  vec2 uv=(cell+.5)*uDot/uSize;
  float aspect=uSize.x/uSize.y;
  vec2 q=(uv-vec2(.5,1.08))*vec2(aspect*.55,1.);
  float glow=1.-smoothstep(0.,1.05,length(q));
  float n=fbm(vec2(uv.x*aspect*2.2,uv.y*2.6)+vec2(uTime*.05,-uTime*.08));
  float field=clamp(glow*(.55+.75*n),0.,1.)*.9;
  float lit=step(bayer8(cell),field);
  vec2 inCell=fract(gl_FragCoord.xy/uDot);
  float square=step(inCell.x,.72)*step(inCell.y,.72);
  vec3 dim=vec3(.85,.38,.12),bright=vec3(1.,.72,.36);
  vec3 col=mix(dim,bright,smoothstep(.35,.95,field));
  float a=lit*square*(.35+.65*field);
  gl_FragColor=vec4(col*a,a);
}`;

export default function HeroDither() {
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    const el = canvas.current!;
    const gl = el.getContext("webgl", { premultipliedAlpha: true, antialias: false });
    if (!gl) return;
    const compile = (type: number, source: string) => { const s = gl.createShader(type)!; gl.shaderSource(s, source); gl.compileShader(s); return s; };
    const program = gl.createProgram()!;
    gl.attachShader(program, compile(gl.VERTEX_SHADER, vertex));
    gl.attachShader(program, compile(gl.FRAGMENT_SHADER, fragment));
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) return;
    gl.useProgram(program);
    gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]), gl.STATIC_DRAW);
    const p = gl.getAttribLocation(program, "p");
    gl.enableVertexAttribArray(p);
    gl.vertexAttribPointer(p, 2, gl.FLOAT, false, 0, 0);
    const uSize = gl.getUniformLocation(program, "uSize"), uTime = gl.getUniformLocation(program, "uTime"), uDot = gl.getUniformLocation(program, "uDot");

    const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
    let frame = 0, last = 0, visible = true;
    const start = performance.now();
    const draw = (now: number) => {
      gl.uniform1f(uTime, still ? 12 : (now - start) / 1000);
      gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
    };
    const resize = () => {
      const dpr = Math.min(devicePixelRatio || 1, 2);
      el.width = Math.round(el.clientWidth * dpr);
      el.height = Math.round(el.clientHeight * dpr);
      gl.viewport(0, 0, el.width, el.height);
      gl.uniform2f(uSize, el.width, el.height);
      gl.uniform1f(uDot, 3 * dpr);
      draw(performance.now());
    };
    const loop = (now: number) => {
      frame = requestAnimationFrame(loop);
      if (now - last < 1000 / 30) return;
      last = now;
      draw(now);
    };
    const run = () => { cancelAnimationFrame(frame); if (!still && visible && !document.hidden) frame = requestAnimationFrame(loop); };
    const sized = new ResizeObserver(resize);
    sized.observe(el);
    const seen = new IntersectionObserver(([entry]) => { visible = entry.isIntersecting; run(); });
    seen.observe(el);
    document.addEventListener("visibilitychange", run);
    resize();
    run();
    return () => { cancelAnimationFrame(frame); sized.disconnect(); seen.disconnect(); document.removeEventListener("visibilitychange", run); };
  }, []);
  return <div className="hero-bg" aria-hidden="true"><canvas ref={canvas}/></div>;
}
