// WebGL2 renderer for packed I420 frames (#1226).
//
// The plain-HTTP H.265 path has no VideoFrame, so the browser cannot convert
// YUV for us. Uploading the three planes as R8 textures and converting in the
// fragment shader removes both the per-pixel JS conversion and the 4-bytes-per-
// pixel RGBA transfer (1.5 B/px for I420).
//
// Kept separate from Webgl2Renderer (which samples a single RGBA texture) so
// each mode owns its own program; both may share the canvas's only GL context.

import { fitRenderSize } from '$lib/render-size';

const VERT = `#version 300 es
in vec2 aPosition;
out vec2 vTexCoord;
void main() {
  vTexCoord = aPosition * 0.5 + 0.5;
  gl_Position = vec4(aPosition, 0.0, 1.0);
}`;

const FRAG = `#version 300 es
precision mediump float;
in vec2 vTexCoord;
uniform sampler2D uY;
uniform sampler2D uU;
uniform sampler2D uV;
out vec4 fragColor;
void main() {
  // Video textures are top-left origin; WebGL is bottom-left.
  vec2 uv = vec2(vTexCoord.x, 1.0 - vTexCoord.y);
  float y = texture(uY, uv).r;
  float u = texture(uU, uv).r - 0.5;
  float v = texture(uV, uv).r - 0.5;
  // BT.601 limited range, matching yuv-rgba.ts.
  float yy = (y - 16.0 / 255.0) * 1.164;
  vec3 rgb = vec3(yy + 1.596 * v, yy - 0.392 * u - 0.813 * v, yy + 2.017 * u);
  fragColor = vec4(clamp(rgb, 0.0, 1.0), 1.0);
}`;

export class Webgl2YuvRenderer {
  private gl: WebGL2RenderingContext | null = null;
  private program: WebGLProgram | null = null;
  private textures: (WebGLTexture | null)[] = [null, null, null];
  private sizes: [number, number][] = [
    [0, 0],
    [0, 0],
    [0, 0],
  ];
  private vao: WebGLVertexArrayObject | null = null;
  private uniforms: (WebGLUniformLocation | null)[] = [null, null, null];

  init(canvas: HTMLCanvasElement): boolean {
    const gl = canvas.getContext('webgl2', {
      alpha: false,
      antialias: false,
      depth: false,
      stencil: false,
      preserveDrawingBuffer: true,
    });
    if (!gl) return false;
    this.gl = gl;

    const vs = this.compile(gl, gl.VERTEX_SHADER, VERT);
    const fs = this.compile(gl, gl.FRAGMENT_SHADER, FRAG);
    if (!vs || !fs) return false;
    const program = gl.createProgram();
    if (!program) return false;
    gl.attachShader(program, vs);
    gl.attachShader(program, fs);
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
      if (import.meta.env.DEV) console.warn('YUV program link failed:', gl.getProgramInfoLog(program));
      return false;
    }
    this.program = program;
    this.uniforms = [
      gl.getUniformLocation(program, 'uY'),
      gl.getUniformLocation(program, 'uU'),
      gl.getUniformLocation(program, 'uV'),
    ];

    const vao = gl.createVertexArray();
    if (!vao) return false;
    this.vao = vao;
    gl.bindVertexArray(vao);
    const vbo = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, -1, 1, -1, 1, 1, -1, 1, 1]), gl.STATIC_DRAW);
    const aPos = gl.getAttribLocation(program, 'aPosition');
    gl.enableVertexAttribArray(aPos);
    gl.vertexAttribPointer(aPos, 2, gl.FLOAT, false, 0, 0);
    gl.bindVertexArray(null);

    gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);
    for (let i = 0; i < 3; i++) {
      const tex = gl.createTexture();
      if (!tex) return false;
      this.textures[i] = tex;
      gl.bindTexture(gl.TEXTURE_2D, tex);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    }
    return true;
  }

  private compile(gl: WebGL2RenderingContext, type: number, source: string): WebGLShader | null {
    const shader = gl.createShader(type);
    if (!shader) return null;
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
      if (import.meta.env.DEV) console.warn('YUV shader compile failed:', gl.getShaderInfoLog(shader));
      gl.deleteShader(shader);
      return null;
    }
    return shader;
  }

  /** Upload an R8 plane, reallocating only when its size changes. */
  private upload(gl: WebGL2RenderingContext, index: number, data: Uint8Array, w: number, h: number): void {
    const tex = this.textures[index];
    if (!tex) return;
    gl.activeTexture(gl.TEXTURE0 + index);
    gl.bindTexture(gl.TEXTURE_2D, tex);
    const [pw, ph] = this.sizes[index];
    if (pw !== w || ph !== h) {
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8, w, h, 0, gl.RED, gl.UNSIGNED_BYTE, data);
      this.sizes[index] = [w, h];
    } else {
      gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, w, h, gl.RED, gl.UNSIGNED_BYTE, data);
    }
  }

  /** Render a packed I420 buffer (Y, then U, then V, tight strides). */
  renderI420(
    canvas: HTMLCanvasElement,
    i420: Uint8Array,
    width: number,
    height: number,
    onResize?: (width: number, height: number) => void,
    opts: { maxDpr?: number } = {},
  ): void {
    const gl = this.gl;
    if (!gl || !this.program || !this.vao) return;
    if (width <= 0 || height <= 0) return;
    const cw = width >> 1;
    const ch = height >> 1;
    const yLen = width * height;
    const uLen = cw * ch;
    if (i420.length < yLen + 2 * uLen) return;

    // Fragment cost scales with the backing store: draw at display size.
    const target = fitRenderSize(
      { width, height },
      { width: canvas.clientWidth, height: canvas.clientHeight },
      { dpr: typeof window !== 'undefined' ? window.devicePixelRatio : 1, maxDpr: opts.maxDpr },
    );
    if (canvas.width !== target.width || canvas.height !== target.height) {
      canvas.width = target.width;
      canvas.height = target.height;
      onResize?.(target.width, target.height);
    }
    gl.viewport(0, 0, canvas.width, canvas.height);

    gl.useProgram(this.program);
    this.upload(gl, 0, i420.subarray(0, yLen), width, height);
    this.upload(gl, 1, i420.subarray(yLen, yLen + uLen), cw, ch);
    this.upload(gl, 2, i420.subarray(yLen + uLen, yLen + 2 * uLen), cw, ch);
    gl.uniform1i(this.uniforms[0], 0);
    gl.uniform1i(this.uniforms[1], 1);
    gl.uniform1i(this.uniforms[2], 2);

    gl.bindVertexArray(this.vao);
    gl.drawArrays(gl.TRIANGLES, 0, 6);
    gl.bindVertexArray(null);
  }

  cleanup(): void {
    const gl = this.gl;
    if (!gl) return;
    for (const tex of this.textures) if (tex) gl.deleteTexture(tex);
    this.textures = [null, null, null];
    if (this.program) gl.deleteProgram(this.program);
    this.program = null;
    if (this.vao) gl.deleteVertexArray(this.vao);
    this.vao = null;
    this.gl = null;
  }
}
