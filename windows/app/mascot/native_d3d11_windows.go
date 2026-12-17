//go:build windows

package mascot

import (
	"errors"
	"fmt"
	"image"
	"math"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modD3D11              = windows.NewLazySystemDLL("d3d11.dll")
	procD3D11CreateDevice = modD3D11.NewProc("D3D11CreateDevice")
	modD3DCompiler        = windows.NewLazySystemDLL("d3dcompiler_47.dll")
	procD3DCompile        = modD3DCompiler.NewProc("D3DCompile")
)

// Standard Windows SDK D3D11 COM vtable slots and enum constants.
const (
	d3dRelease = 2

	// ID3DBlob
	d3dBlobGetBufferPointer = 3
	d3dBlobGetBufferSize    = 4

	// ID3D11Device
	d3dDevCreateBuffer             = 3
	d3dDevCreateTexture2D          = 5
	d3dDevCreateShaderResourceView = 7
	d3dDevCreateRenderTargetView   = 9
	d3dDevCreateDepthStencilView   = 10
	d3dDevCreateInputLayout        = 11
	d3dDevCreateVertexShader       = 12
	d3dDevCreatePixelShader        = 15
	d3dDevCreateBlendState         = 20
	d3dDevCreateDepthStencilState  = 21
	d3dDevCreateRasterizerState    = 22
	d3dDevCreateSamplerState       = 23

	// ID3D11DeviceContext
	d3dCtxVSSetConstantBuffers   = 7
	d3dCtxPSSetShaderResources   = 8
	d3dCtxPSSetShader            = 9
	d3dCtxPSSetSamplers          = 10
	d3dCtxVSSetShader            = 11
	d3dCtxDrawIndexed            = 12
	d3dCtxDraw                   = 13
	d3dCtxMap                    = 14
	d3dCtxUnmap                  = 15
	d3dCtxPSSetConstantBuffers   = 16
	d3dCtxIASetInputLayout       = 17
	d3dCtxIASetVertexBuffers     = 18
	d3dCtxIASetIndexBuffer       = 19
	d3dCtxIASetPrimitiveTopology = 24
	d3dCtxOMSetRenderTargets     = 33
	d3dCtxOMSetBlendState        = 35
	d3dCtxOMSetDepthStencilState = 36
	d3dCtxRSSetState             = 43
	d3dCtxRSSetViewports         = 44
	d3dCtxCopySubresourceRegion  = 46
	d3dCtxCopyResource           = 47
	d3dCtxUpdateSubresource      = 48
	d3dCtxClearRenderTargetView  = 50
	d3dCtxResolveSubresource     = 57
	d3dCtxClearState             = 110
	d3dCtxFlush                  = 111

	d3dDriverTypeHardware = 1
	d3dSDKVersion         = 7
	d3dFlagSingleThreaded = 0x1

	dxgiFormatR32G32B32Float = 6
	dxgiFormatR32G32Float    = 16
	dxgiFormatR8G8B8A8Unorm  = 28
	dxgiFormatR32Typeless    = 39
	dxgiFormatD32Float       = 40
	dxgiFormatR32Float       = 41
	dxgiFormatR32Uint        = 42
	dxgiFormatR32Sint        = 43

	d3dUsageDefault = 0
	d3dUsageDynamic = 2
	d3dUsageStaging = 3

	d3dBindVertexBuffer   = 0x1
	d3dBindIndexBuffer    = 0x2
	d3dBindConstantBuffer = 0x4
	d3dBindShaderResource = 0x8
	d3dBindRenderTarget   = 0x20
	d3dBindDepthStencil   = 0x40

	d3dCPUAccessWrite = 0x10000
	d3dCPUAccessRead  = 0x20000

	d3dMapRead         = 1
	d3dMapWriteDiscard = 4

	d3dTopologyTriangleList  = 4
	d3dTopologyTriangleStrip = 5

	d3dCullNone  = 1
	d3dCullFront = 2
	d3dCullBack  = 3

	d3dFillSolid = 3

	d3dComparisonNever   = 1
	d3dComparisonGreater = 5
	d3dComparisonAlways  = 8

	d3dStencilOpKeep = 1

	d3dBlendOne         = 2
	d3dBlendInvSrcAlpha = 6
	d3dBlendOpAdd       = 1

	d3dDSVDimTex2DMS = 5
	d3dRTVDimTex2D   = 4
	d3dRTVDimTex2DMS = 6
	d3dSRVDimTex2D   = 4
	d3dSRVDimTex2DMS = 6

	d3dFilterLinear = 0x15
	d3dAddressClamp = 3

	d3dReverseZNear = 0.5
)

//go:uintptrescapes
func d3dCall(obj uintptr, slot int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&obj)))
	fn := *(*uintptr)(unsafe.Add(*(*unsafe.Pointer)(unsafe.Pointer(&vtbl)), slot*int(unsafe.Sizeof(uintptr(0)))))
	var a [16]uintptr
	a[0] = obj
	n := copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n+1]...)
	return r
}

func d3dFailed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func d3dFree(obj *uintptr) {
	if *obj != 0 {
		d3dCall(*obj, d3dRelease)
		*obj = 0
	}
}

type d3dBufferDesc struct {
	ByteWidth, Usage, BindFlags, CPUAccessFlags, MiscFlags, StructureByteStride uint32
}

type d3dSubresourceData struct {
	SysMem                   uintptr
	SysMemPitch, SysMemSlice uint32
}

type d3dTexture2DDesc struct {
	Width, Height, MipLevels, ArraySize, Format uint32
	SampleCount, SampleQuality                  uint32
	Usage, BindFlags, CPUAccessFlags, MiscFlags uint32
}

type d3dInputElement struct {
	SemanticName         *byte
	SemanticIndex        uint32
	Format               uint32
	InputSlot            uint32
	AlignedByteOffset    uint32
	InputSlotClass       uint32
	InstanceDataStepRate uint32
}

type d3dRTBlend struct {
	BlendEnable                                 int32
	SrcBlend, DestBlend, BlendOp                uint32
	SrcBlendAlpha, DestBlendAlpha, BlendOpAlpha uint32
	WriteMask                                   uint8
	_                                           [3]byte
}

type d3dBlendDesc struct {
	AlphaToCoverage, IndependentBlend int32
	RenderTarget                      [8]d3dRTBlend
}

type d3dDepthStencilOpDesc struct {
	FailOp, DepthFailOp, PassOp, Func uint32
}

type d3dDepthStencilDesc struct {
	DepthEnable      int32
	DepthWriteMask   uint32
	DepthFunc        uint32
	StencilEnable    int32
	StencilReadMask  uint8
	StencilWriteMask uint8
	_                [2]byte
	FrontFace        d3dDepthStencilOpDesc
	BackFace         d3dDepthStencilOpDesc
}

type d3dRasterizerDesc struct {
	FillMode, CullMode   uint32
	FrontCCW             int32
	DepthBias            int32
	DepthBiasClamp       float32
	SlopeScaledDepthBias float32
	DepthClip, Scissor   int32
	Multisample, AALines int32
}

type d3dSamplerDesc struct {
	Filter                       uint32
	AddressU, AddressV, AddressW uint32
	MipLODBias                   float32
	MaxAnisotropy                uint32
	ComparisonFunc               uint32
	BorderColor                  [4]float32
	MinLOD, MaxLOD               float32
}

type d3dRTVDesc struct {
	Format        uint32
	ViewDimension uint32
	MipSlice      uint32
	_             [2]uint32
}

type d3dDSVDesc struct {
	Format        uint32
	ViewDimension uint32
	Flags         uint32
	_             [2]uint32
}

type d3dSRVDesc struct {
	Format          uint32
	ViewDimension   uint32
	MostDetailedMip uint32
	MipLevels       uint32
	_               [2]uint32
}

type d3dViewport struct {
	TopLeftX, TopLeftY, Width, Height, MinDepth, MaxDepth float32
}

type d3dMapped struct {
	Data       uintptr
	RowPitch   uint32
	DepthPitch uint32
}

type d3dCBFrame struct {
	Eye        [4]float32
	Right      [4]float32
	Up         [4]float32
	Forward    [4]float32
	ProjParams [4]float32 // 2*focal/w, 2*focal/h, near, 0
}

type d3dCBDraw struct {
	Row0        [4]float32
	Row1        [4]float32
	Row2        [4]float32
	BodyDeform  [4]float32 // scaleX, scaleY, scaleZ, sx
	BodyDeform2 [4]float32 // fwd, useBodyDeform, texHalf, useVertColor
	Color       [4]float32
}

type d3dCBWhisker struct {
	Bounds     [4]float32 // x0, y0, x1, y1
	Viewport   [4]float32 // w, h, splitT, count
	InnerColor [4]float32
	OuterColor [4]float32
	Pts        [17][4]float32 // x, y, z_ndc, radius
}

type d3dCBOutline struct {
	W, H, Pad, Inner int32
	Reach            int32
	Fraction         float32
	_                [2]float32
}

const mascotHLSL = `
cbuffer FrameCB : register(b0) {
    float4 cbEye;
    float4 cbRight;
    float4 cbUp;
    float4 cbForward;
    float4 cbProj; // 2*focal/w, 2*focal/h, near, 0
};

cbuffer DrawCB : register(b1) {
    float4 cbRow0;
    float4 cbRow1;
    float4 cbRow2;
    float4 cbBodyDeform;  // scaleX, scaleY, scaleZ, sx
    float4 cbBodyDeform2; // fwd, useBodyDeform, texHalf, useVertColor
    float4 cbDrawColor;
};

cbuffer KeysCB : register(b2) {
    float4 cbKeys[128]; // x = yOffset, yzw = rgb
};

Texture2D<float4> coatTex : register(t0);
SamplerState linearSamp : register(s0);

struct SceneIn {
    float3 pos : POSITION;
    float2 uv : TEXCOORD0;
    float4 col : COLOR0;
    int keyIdx : BLENDINDICES0;
};

struct SceneOut {
    float4 pos : SV_Position;
    float2 uv : TEXCOORD0;
    float4 col : COLOR0;
};

SceneOut VSScene(SceneIn input) {
    SceneOut o;
    float3 world;
    float4 color = cbDrawColor;
    if (cbBodyDeform2.y > 0.5) {
        float3 p = input.pos * cbBodyDeform.xyz;
        float sx = cbBodyDeform.w;
        float fwd = cbBodyDeform2.x;
        world = float3(p.x + sx * p.y, p.y * (1.0 - fwd * fwd * 0.35), p.z + fwd * p.y + 0.08);
    } else if (input.keyIdx >= 0) {
        float4 kd = cbKeys[input.keyIdx];
        world = input.pos + float3(0.0, kd.x, 0.0);
        color = float4(kd.yzw, 1.0);
    } else {
        float4 wp = float4(input.pos, 1.0);
        world = float3(dot(cbRow0, wp), dot(cbRow1, wp), dot(cbRow2, wp));
        if (cbBodyDeform2.w > 0.5) {
            color = input.col;
        }
    }
    float3 d = world - cbEye.xyz;
    float xc = dot(d, cbRight.xyz);
    float yc = dot(d, cbUp.xyz);
    float zc = dot(d, cbForward.xyz);
    o.pos = float4(xc * cbProj.x, yc * cbProj.y, cbProj.z, zc);
    o.uv = input.uv;
    o.col = color;
    return o;
}

float4 PSScene(SceneOut input) : SV_Target {
    if (cbBodyDeform2.z >= 0.0) {
        float halfIdx = cbBodyDeform2.z;
        float u = clamp((input.uv.x + halfIdx) * 0.5, (halfIdx * 256.0 + 0.5) / 512.0, (halfIdx * 256.0 + 255.5) / 512.0);
        float v = clamp(1.0 - input.uv.y, 0.5 / 256.0, 255.5 / 256.0);
        float4 tex = coatTex.Sample(linearSamp, float2(u, v));
        return float4(tex.rgb * input.col.rgb, 1.0);
    }
    return float4(input.col.rgb, 1.0);
}

struct FullOut {
    float4 pos : SV_Position;
};

FullOut VSFull(uint vid : SV_VertexID) {
    FullOut o;
    float2 p = float2((vid == 2) ? 3.0 : -1.0, (vid == 1) ? 3.0 : -1.0);
    o.pos = float4(p, 0.0, 1.0);
    return o;
}

float4 PSDepthZero(FullOut input) : SV_Target {
    return float4(0.0, 0.0, 0.0, 0.0);
}

cbuffer WhiskerCB : register(b0) {
    float4 cbWBounds;   // x0, y0, x1, y1
    float4 cbWViewport; // w, h, splitT, count
    float4 cbWInner;
    float4 cbWOuter;
    float4 cbWPts[17];  // x, y, z_ndc, radius
};

Texture2DMS<float, 4> depthMS : register(t0);

FullOut VSWhisker(uint vid : SV_VertexID) {
    FullOut o;
    float x = ((vid & 1) != 0) ? cbWBounds.z : cbWBounds.x;
    float y = ((vid & 2) != 0) ? cbWBounds.w : cbWBounds.y;
    float nx = (x / cbWViewport.x) * 2.0 - 1.0;
    float ny = 1.0 - (y / cbWViewport.y) * 2.0;
    o.pos = float4(nx, ny, 0.0, 1.0);
    return o;
}

float4 PSWhisker(FullOut input) : SV_Target {
    float2 p = input.pos.xy;
    float bestD2 = 1e30;
    float bestZ = 0.0;
    float bestR = 0.0;
    float bestT = 0.0;
    [unroll]
    for (int k = 0; k < 16; k++) {
        float4 a = cbWPts[k];
        float4 b = cbWPts[k + 1];
        float2 d = b.xy - a.xy;
        float len2 = dot(d, d);
        float u = 0.0;
        if (len2 > 1e-12) {
            u = saturate(dot(p - a.xy, d) / len2);
        }
        float2 diff = p - (a.xy + u * d);
        float d2 = dot(diff, diff);
        if (d2 < bestD2) {
            bestD2 = d2;
            bestZ = a.z + u * (b.z - a.z);
            bestR = a.w + u * (b.w - a.w);
            bestT = (float(k) + u) / 16.0;
        }
    }
    float dist = sqrt(bestD2);
    float cov = min(bestR, dist + 0.5) - max(-bestR, dist - 0.5);
    if (cov <= 0.0) {
        discard;
    }
    int2 coord = int2(input.pos.xy);
    int visible = 0;
    [unroll]
    for (int s = 0; s < 4; s++) {
        if (bestZ > depthMS.Load(coord, s)) {
            visible++;
        }
    }
    if (visible == 0) {
        discard;
    }
    float srcA = saturate(cov * (float(visible) * 0.25));
    float splitT = cbWViewport.z;
    float blend = saturate((bestT - (splitT - 0.05)) / 0.1);
    float3 rgb = lerp(cbWInner.rgb, cbWOuter.rgb, blend);
    return float4(rgb * srcA, srcA);
}

cbuffer OutlineCB : register(b0) {
    int cbOW;
    int cbOH;
    int cbOPad;
    int cbOInner;
    int cbOReach;
    float cbOFraction;
    float2 cbOPad2;
};

Texture2D<float4> resolvedTex : register(t0);

float4 PSOutline(FullOut input) : SV_Target {
    int2 dst = int2(input.pos.xy);
    int2 src = dst - int2(cbOPad, cbOPad);
    float4 c = float4(0.0, 0.0, 0.0, 0.0);
    if (src.x >= 0 && src.x < cbOW && src.y >= 0 && src.y < cbOH) {
        c = resolvedTex.Load(int3(src, 0));
    }
    if (c.a >= 0.9999) {
        return c;
    }
    float nearMax = 0.0;
    float farMax = 0.0;
    int inner = cbOInner;
    int reach = cbOReach;
    int innerR2 = inner * inner + inner;
    int reachR2 = reach * reach + reach;
    for (int dy = -reach; dy <= reach; dy++) {
        int sy = src.y + dy;
        if (sy < 0 || sy >= cbOH) {
            continue;
        }
        int hxFar = int(floor(sqrt(float(reachR2 - dy * dy)) + 1e-4));
        int hxNear = -1;
        if (abs(dy) <= inner) {
            hxNear = int(floor(sqrt(float(innerR2 - dy * dy)) + 1e-4));
        }
        int x0 = max(-hxFar, -src.x);
        int x1 = min(hxFar, cbOW - 1 - src.x);
        for (int dx = x0; dx <= x1; dx++) {
            float a = resolvedTex.Load(int3(src.x + dx, sy, 0)).a;
            farMax = max(farMax, a);
            if (abs(dx) <= hxNear) {
                nearMax = max(nearMax, a);
            }
        }
    }
    float cov = lerp(nearMax, farMax, cbOFraction);
    float o = cov * (1.0 - c.a);
    float3 outlineRGB = float3(241.0 / 255.0, 238.0 / 255.0, 226.0 / 255.0);
    return float4(c.rgb + outlineRGB * o, c.a + o);
}
`

type d3dStaticMesh struct {
	vb, ib     uintptr
	indexCount uint32
}

type d3d11Renderer struct {
	device, ctx uintptr

	vsScene, psScene     uintptr
	vsFull, psDepthZero  uintptr
	vsWhisker, psWhisker uintptr
	psOutline            uintptr
	layout               uintptr

	rsCullNone, rsCullFront, rsCullBack  uintptr
	dsDepthGreater, dsDepthAlways, dsOff uintptr
	bsOpaque, bsNoColor, bsPremulOver    uintptr
	samplerLinear                        uintptr

	cbFrame, cbDraw, cbKeys, cbWhisker, cbOutline uintptr

	meshes [4]d3dStaticMesh

	kbVB, kbIB   uintptr
	kbIndexCount uint32
	kbLayoutRev  uint64
	dynVB, dynIB uintptr
	dynVertCap   int
	dynIndexCap  int

	coatTex, coatSRV uintptr
	coatW, coatH     int
	coatRev          uint64

	w, h, pad                 int
	msaaColor, msaaColorRTV   uintptr
	msaaDepth, msaaDepthDSV   uintptr
	msaaDepthSRV              uintptr
	resolvedColor             uintptr
	resolvedColorRTV          uintptr
	resolvedColorSRV          uintptr
	finalColor, finalColorRTV uintptr
	staging                   uintptr
}

func compileHLSL(entry, target string) ([]byte, error) {
	if err := procD3DCompile.Find(); err != nil {
		return nil, err
	}
	srcBytes := []byte(mascotHLSL)
	entryZ := append([]byte(entry), 0)
	targetZ := append([]byte(target), 0)
	var codeBlob, errBlob uintptr
	const optimizeLevel3 = 1 << 15
	hr, _, _ := procD3DCompile.Call(
		uintptr(unsafe.Pointer(&srcBytes[0])),
		uintptr(len(srcBytes)),
		0, 0, 0,
		uintptr(unsafe.Pointer(&entryZ[0])),
		uintptr(unsafe.Pointer(&targetZ[0])),
		optimizeLevel3,
		0,
		uintptr(unsafe.Pointer(&codeBlob)),
		uintptr(unsafe.Pointer(&errBlob)),
	)
	defer d3dFree(&errBlob)
	if d3dFailed(hr) || codeBlob == 0 {
		msg := fmt.Sprintf("hr=%#x", uint32(hr))
		if errBlob != 0 {
			p := d3dCall(errBlob, d3dBlobGetBufferPointer)
			n := d3dCall(errBlob, d3dBlobGetBufferSize)
			if p != 0 && n > 0 {
				msg = string(unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), int(n)))
			}
		}
		return nil, fmt.Errorf("d3dcompile %s/%s: %s", entry, target, msg)
	}
	defer d3dFree(&codeBlob)
	p := d3dCall(codeBlob, d3dBlobGetBufferPointer)
	n := d3dCall(codeBlob, d3dBlobGetBufferSize)
	out := make([]byte, int(n))
	copy(out, unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), int(n)))
	return out, nil
}

func newD3D11Renderer() (*d3d11Renderer, error) {
	if err := procD3D11CreateDevice.Find(); err != nil {
		return nil, err
	}
	levels := [2]uint32{0xb000, 0xa100} // 11_0, 10_1
	var gotLevel uint32
	r := &d3d11Renderer{}
	hr, _, _ := procD3D11CreateDevice.Call(
		0,
		d3dDriverTypeHardware,
		0,
		d3dFlagSingleThreaded,
		uintptr(unsafe.Pointer(&levels[0])),
		uintptr(len(levels)),
		d3dSDKVersion,
		uintptr(unsafe.Pointer(&r.device)),
		uintptr(unsafe.Pointer(&gotLevel)),
		uintptr(unsafe.Pointer(&r.ctx)),
	)
	if d3dFailed(hr) || r.device == 0 || r.ctx == 0 {
		r.release()
		return nil, fmt.Errorf("d3d11 create hardware device: %#x", uint32(hr))
	}
	if err := r.initPipeline(); err != nil {
		r.release()
		return nil, err
	}
	return r, nil
}

func (r *d3d11Renderer) initPipeline() error {
	vsSceneCode, err := compileHLSL("VSScene", "vs_4_1")
	if err != nil {
		return err
	}
	psSceneCode, err := compileHLSL("PSScene", "ps_4_1")
	if err != nil {
		return err
	}
	vsFullCode, err := compileHLSL("VSFull", "vs_4_1")
	if err != nil {
		return err
	}
	psDepthZeroCode, err := compileHLSL("PSDepthZero", "ps_4_1")
	if err != nil {
		return err
	}
	vsWhiskerCode, err := compileHLSL("VSWhisker", "vs_4_1")
	if err != nil {
		return err
	}
	psWhiskerCode, err := compileHLSL("PSWhisker", "ps_4_1")
	if err != nil {
		return err
	}
	psOutlineCode, err := compileHLSL("PSOutline", "ps_4_1")
	if err != nil {
		return err
	}

	if hr := d3dCall(r.device, d3dDevCreateVertexShader, uintptr(unsafe.Pointer(&vsSceneCode[0])), uintptr(len(vsSceneCode)), 0, uintptr(unsafe.Pointer(&r.vsScene))); d3dFailed(hr) {
		return fmt.Errorf("create VSScene: %#x", uint32(hr))
	}
	if hr := d3dCall(r.device, d3dDevCreatePixelShader, uintptr(unsafe.Pointer(&psSceneCode[0])), uintptr(len(psSceneCode)), 0, uintptr(unsafe.Pointer(&r.psScene))); d3dFailed(hr) {
		return fmt.Errorf("create PSScene: %#x", uint32(hr))
	}
	if hr := d3dCall(r.device, d3dDevCreateVertexShader, uintptr(unsafe.Pointer(&vsFullCode[0])), uintptr(len(vsFullCode)), 0, uintptr(unsafe.Pointer(&r.vsFull))); d3dFailed(hr) {
		return fmt.Errorf("create VSFull: %#x", uint32(hr))
	}
	if hr := d3dCall(r.device, d3dDevCreatePixelShader, uintptr(unsafe.Pointer(&psDepthZeroCode[0])), uintptr(len(psDepthZeroCode)), 0, uintptr(unsafe.Pointer(&r.psDepthZero))); d3dFailed(hr) {
		return fmt.Errorf("create PSDepthZero: %#x", uint32(hr))
	}
	if hr := d3dCall(r.device, d3dDevCreateVertexShader, uintptr(unsafe.Pointer(&vsWhiskerCode[0])), uintptr(len(vsWhiskerCode)), 0, uintptr(unsafe.Pointer(&r.vsWhisker))); d3dFailed(hr) {
		return fmt.Errorf("create VSWhisker: %#x", uint32(hr))
	}
	if hr := d3dCall(r.device, d3dDevCreatePixelShader, uintptr(unsafe.Pointer(&psWhiskerCode[0])), uintptr(len(psWhiskerCode)), 0, uintptr(unsafe.Pointer(&r.psWhisker))); d3dFailed(hr) {
		return fmt.Errorf("create PSWhisker: %#x", uint32(hr))
	}
	if hr := d3dCall(r.device, d3dDevCreatePixelShader, uintptr(unsafe.Pointer(&psOutlineCode[0])), uintptr(len(psOutlineCode)), 0, uintptr(unsafe.Pointer(&r.psOutline))); d3dFailed(hr) {
		return fmt.Errorf("create PSOutline: %#x", uint32(hr))
	}

	semPos := []byte("POSITION\x00")
	semTex := []byte("TEXCOORD\x00")
	semCol := []byte("COLOR\x00")
	semIdx := []byte("BLENDINDICES\x00")
	elems := [4]d3dInputElement{
		{SemanticName: &semPos[0], Format: dxgiFormatR32G32B32Float, AlignedByteOffset: 0},
		{SemanticName: &semTex[0], Format: dxgiFormatR32G32Float, AlignedByteOffset: 12},
		{SemanticName: &semCol[0], Format: dxgiFormatR8G8B8A8Unorm, AlignedByteOffset: 20},
		{SemanticName: &semIdx[0], Format: dxgiFormatR32Sint, AlignedByteOffset: 24},
	}
	if hr := d3dCall(r.device, d3dDevCreateInputLayout, uintptr(unsafe.Pointer(&elems[0])), uintptr(len(elems)), uintptr(unsafe.Pointer(&vsSceneCode[0])), uintptr(len(vsSceneCode)), uintptr(unsafe.Pointer(&r.layout))); d3dFailed(hr) {
		return fmt.Errorf("create input layout: %#x", uint32(hr))
	}

	// Rasterizer states (FrontCCW=0 means CW is front).
	for _, cfg := range []struct {
		cull uint32
		dst  *uintptr
	}{
		{d3dCullNone, &r.rsCullNone},
		{d3dCullFront, &r.rsCullFront},
		{d3dCullBack, &r.rsCullBack},
	} {
		desc := d3dRasterizerDesc{FillMode: d3dFillSolid, CullMode: cfg.cull, FrontCCW: 0, DepthClip: 1, Multisample: 1}
		if hr := d3dCall(r.device, d3dDevCreateRasterizerState, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(cfg.dst))); d3dFailed(hr) {
			return fmt.Errorf("create rasterizer state: %#x", uint32(hr))
		}
	}

	// Depth-stencil states.
	opKeep := d3dDepthStencilOpDesc{d3dStencilOpKeep, d3dStencilOpKeep, d3dStencilOpKeep, d3dComparisonAlways}
	dsGreater := d3dDepthStencilDesc{DepthEnable: 1, DepthWriteMask: 1, DepthFunc: d3dComparisonGreater, FrontFace: opKeep, BackFace: opKeep}
	if hr := d3dCall(r.device, d3dDevCreateDepthStencilState, uintptr(unsafe.Pointer(&dsGreater)), uintptr(unsafe.Pointer(&r.dsDepthGreater))); d3dFailed(hr) {
		return fmt.Errorf("create dsDepthGreater: %#x", uint32(hr))
	}
	dsAlways := d3dDepthStencilDesc{DepthEnable: 1, DepthWriteMask: 1, DepthFunc: d3dComparisonAlways, FrontFace: opKeep, BackFace: opKeep}
	if hr := d3dCall(r.device, d3dDevCreateDepthStencilState, uintptr(unsafe.Pointer(&dsAlways)), uintptr(unsafe.Pointer(&r.dsDepthAlways))); d3dFailed(hr) {
		return fmt.Errorf("create dsDepthAlways: %#x", uint32(hr))
	}
	dsOff := d3dDepthStencilDesc{DepthEnable: 0, DepthWriteMask: 0, DepthFunc: d3dComparisonAlways, FrontFace: opKeep, BackFace: opKeep}
	if hr := d3dCall(r.device, d3dDevCreateDepthStencilState, uintptr(unsafe.Pointer(&dsOff)), uintptr(unsafe.Pointer(&r.dsOff))); d3dFailed(hr) {
		return fmt.Errorf("create dsOff: %#x", uint32(hr))
	}

	// Blend states.
	bsOpaque := d3dBlendDesc{}
	bsOpaque.RenderTarget[0] = d3dRTBlend{WriteMask: 0x0F}
	if hr := d3dCall(r.device, d3dDevCreateBlendState, uintptr(unsafe.Pointer(&bsOpaque)), uintptr(unsafe.Pointer(&r.bsOpaque))); d3dFailed(hr) {
		return fmt.Errorf("create bsOpaque: %#x", uint32(hr))
	}
	bsNoColor := d3dBlendDesc{}
	bsNoColor.RenderTarget[0] = d3dRTBlend{WriteMask: 0}
	if hr := d3dCall(r.device, d3dDevCreateBlendState, uintptr(unsafe.Pointer(&bsNoColor)), uintptr(unsafe.Pointer(&r.bsNoColor))); d3dFailed(hr) {
		return fmt.Errorf("create bsNoColor: %#x", uint32(hr))
	}
	bsOver := d3dBlendDesc{}
	bsOver.RenderTarget[0] = d3dRTBlend{
		BlendEnable:    1,
		SrcBlend:       d3dBlendOne,
		DestBlend:      d3dBlendInvSrcAlpha,
		BlendOp:        d3dBlendOpAdd,
		SrcBlendAlpha:  d3dBlendOne,
		DestBlendAlpha: d3dBlendInvSrcAlpha,
		BlendOpAlpha:   d3dBlendOpAdd,
		WriteMask:      0x0F,
	}
	if hr := d3dCall(r.device, d3dDevCreateBlendState, uintptr(unsafe.Pointer(&bsOver)), uintptr(unsafe.Pointer(&r.bsPremulOver))); d3dFailed(hr) {
		return fmt.Errorf("create bsPremulOver: %#x", uint32(hr))
	}

	samp := d3dSamplerDesc{
		Filter:         d3dFilterLinear,
		AddressU:       d3dAddressClamp,
		AddressV:       d3dAddressClamp,
		AddressW:       d3dAddressClamp,
		MaxAnisotropy:  1,
		ComparisonFunc: d3dComparisonNever,
		MaxLOD:         math.MaxFloat32,
	}
	if hr := d3dCall(r.device, d3dDevCreateSamplerState, uintptr(unsafe.Pointer(&samp)), uintptr(unsafe.Pointer(&r.samplerLinear))); d3dFailed(hr) {
		return fmt.Errorf("create sampler: %#x", uint32(hr))
	}

	// Constant buffers.
	for _, cb := range []struct {
		size uint32
		dst  *uintptr
	}{
		{uint32(unsafe.Sizeof(d3dCBFrame{})), &r.cbFrame},
		{uint32(unsafe.Sizeof(d3dCBDraw{})), &r.cbDraw},
		{uint32(gpuMaxKeys * unsafe.Sizeof(gpuKeyDraw{})), &r.cbKeys},
		{uint32(unsafe.Sizeof(d3dCBWhisker{})), &r.cbWhisker},
		{uint32(unsafe.Sizeof(d3dCBOutline{})), &r.cbOutline},
	} {
		desc := d3dBufferDesc{ByteWidth: cb.size, Usage: d3dUsageDefault, BindFlags: d3dBindConstantBuffer}
		if hr := d3dCall(r.device, d3dDevCreateBuffer, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(cb.dst))); d3dFailed(hr) {
			return fmt.Errorf("create constant buffer (%d B): %#x", cb.size, uint32(hr))
		}
	}

	// Upload static meshes once.
	staticSources := [4]modelMesh{bodyMesh, unitSphere, earMesh, earInner}
	for i, src := range staticSources {
		m, err := r.uploadStaticMesh(src)
		if err != nil {
			return err
		}
		r.meshes[i] = m
	}
	return nil
}

func (r *d3d11Renderer) uploadStaticMesh(m modelMesh) (d3dStaticMesh, error) {
	verts := make([]gpuVertex, len(m.vertices))
	for i, v := range m.vertices {
		verts[i] = gpuVertex{
			X:      float32(v.p.x),
			Y:      float32(v.p.y),
			Z:      float32(v.p.z),
			U:      float32(v.u),
			V:      float32(v.v),
			Color:  0xffffffff,
			KeyIdx: -1,
		}
	}
	indices := make([]uint32, 0, len(m.indices)*3)
	for _, ix := range m.indices {
		indices = append(indices, uint32(ix[0]), uint32(ix[1]), uint32(ix[2]))
	}
	return r.uploadRawMesh(verts, indices)
}

func (r *d3d11Renderer) uploadRawMesh(verts []gpuVertex, indices []uint32) (d3dStaticMesh, error) {
	var out d3dStaticMesh
	if len(verts) == 0 || len(indices) == 0 {
		return out, nil
	}
	vbDesc := d3dBufferDesc{
		ByteWidth: uint32(len(verts) * int(unsafe.Sizeof(gpuVertex{}))),
		Usage:     d3dUsageDefault,
		BindFlags: d3dBindVertexBuffer,
	}
	vbData := d3dSubresourceData{SysMem: uintptr(unsafe.Pointer(&verts[0]))}
	if hr := d3dCall(r.device, d3dDevCreateBuffer, uintptr(unsafe.Pointer(&vbDesc)), uintptr(unsafe.Pointer(&vbData)), uintptr(unsafe.Pointer(&out.vb))); d3dFailed(hr) {
		return out, fmt.Errorf("create static vb: %#x", uint32(hr))
	}
	ibDesc := d3dBufferDesc{
		ByteWidth: uint32(len(indices) * 4),
		Usage:     d3dUsageDefault,
		BindFlags: d3dBindIndexBuffer,
	}
	ibData := d3dSubresourceData{SysMem: uintptr(unsafe.Pointer(&indices[0]))}
	if hr := d3dCall(r.device, d3dDevCreateBuffer, uintptr(unsafe.Pointer(&ibDesc)), uintptr(unsafe.Pointer(&ibData)), uintptr(unsafe.Pointer(&out.ib))); d3dFailed(hr) {
		d3dFree(&out.vb)
		return out, fmt.Errorf("create static ib: %#x", uint32(hr))
	}
	out.indexCount = uint32(len(indices))
	return out, nil
}

func (r *d3d11Renderer) ensureTargets(w, h, pad int) error {
	if r.w == w && r.h == h && r.pad == pad && r.msaaColor != 0 {
		return nil
	}
	r.releaseTargets()
	outW, outH := w+2*pad, h+2*pad

	// 4x MSAA Color RT
	msaaDesc := d3dTexture2DDesc{
		Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1,
		Format: dxgiFormatR8G8B8A8Unorm, SampleCount: 4, SampleQuality: 0,
		Usage: d3dUsageDefault, BindFlags: d3dBindRenderTarget,
	}
	if hr := d3dCall(r.device, d3dDevCreateTexture2D, uintptr(unsafe.Pointer(&msaaDesc)), 0, uintptr(unsafe.Pointer(&r.msaaColor))); d3dFailed(hr) {
		return fmt.Errorf("create msaaColor: %#x", uint32(hr))
	}
	msaaRTVDesc := d3dRTVDesc{Format: dxgiFormatR8G8B8A8Unorm, ViewDimension: d3dRTVDimTex2DMS}
	if hr := d3dCall(r.device, d3dDevCreateRenderTargetView, r.msaaColor, uintptr(unsafe.Pointer(&msaaRTVDesc)), uintptr(unsafe.Pointer(&r.msaaColorRTV))); d3dFailed(hr) {
		return fmt.Errorf("create msaaColorRTV: %#x", uint32(hr))
	}

	// 4x MSAA Depth (R32_TYPELESS -> D32_FLOAT DSV + R32_FLOAT SRV)
	depthDesc := d3dTexture2DDesc{
		Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1,
		Format: dxgiFormatR32Typeless, SampleCount: 4, SampleQuality: 0,
		Usage: d3dUsageDefault, BindFlags: d3dBindDepthStencil | d3dBindShaderResource,
	}
	if hr := d3dCall(r.device, d3dDevCreateTexture2D, uintptr(unsafe.Pointer(&depthDesc)), 0, uintptr(unsafe.Pointer(&r.msaaDepth))); d3dFailed(hr) {
		return fmt.Errorf("create msaaDepth: %#x", uint32(hr))
	}
	dsvDesc := d3dDSVDesc{Format: dxgiFormatD32Float, ViewDimension: d3dDSVDimTex2DMS}
	if hr := d3dCall(r.device, d3dDevCreateDepthStencilView, r.msaaDepth, uintptr(unsafe.Pointer(&dsvDesc)), uintptr(unsafe.Pointer(&r.msaaDepthDSV))); d3dFailed(hr) {
		return fmt.Errorf("create msaaDepthDSV: %#x", uint32(hr))
	}
	depthSRVDesc := d3dSRVDesc{Format: dxgiFormatR32Float, ViewDimension: d3dSRVDimTex2DMS}
	if hr := d3dCall(r.device, d3dDevCreateShaderResourceView, r.msaaDepth, uintptr(unsafe.Pointer(&depthSRVDesc)), uintptr(unsafe.Pointer(&r.msaaDepthSRV))); d3dFailed(hr) {
		return fmt.Errorf("create msaaDepthSRV: %#x", uint32(hr))
	}

	// Resolved Color (single-sample w x h, RTV for whiskers + SRV for outline)
	resDesc := d3dTexture2DDesc{
		Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1,
		Format: dxgiFormatR8G8B8A8Unorm, SampleCount: 1, SampleQuality: 0,
		Usage: d3dUsageDefault, BindFlags: d3dBindRenderTarget | d3dBindShaderResource,
	}
	if hr := d3dCall(r.device, d3dDevCreateTexture2D, uintptr(unsafe.Pointer(&resDesc)), 0, uintptr(unsafe.Pointer(&r.resolvedColor))); d3dFailed(hr) {
		return fmt.Errorf("create resolvedColor: %#x", uint32(hr))
	}
	resRTVDesc := d3dRTVDesc{Format: dxgiFormatR8G8B8A8Unorm, ViewDimension: d3dRTVDimTex2D}
	if hr := d3dCall(r.device, d3dDevCreateRenderTargetView, r.resolvedColor, uintptr(unsafe.Pointer(&resRTVDesc)), uintptr(unsafe.Pointer(&r.resolvedColorRTV))); d3dFailed(hr) {
		return fmt.Errorf("create resolvedColorRTV: %#x", uint32(hr))
	}
	resSRVDesc := d3dSRVDesc{Format: dxgiFormatR8G8B8A8Unorm, ViewDimension: d3dSRVDimTex2D, MipLevels: 1}
	if hr := d3dCall(r.device, d3dDevCreateShaderResourceView, r.resolvedColor, uintptr(unsafe.Pointer(&resSRVDesc)), uintptr(unsafe.Pointer(&r.resolvedColorSRV))); d3dFailed(hr) {
		return fmt.Errorf("create resolvedColorSRV: %#x", uint32(hr))
	}

	// Final Color (outW x outH) + Staging Readback
	finalDesc := d3dTexture2DDesc{
		Width: uint32(outW), Height: uint32(outH), MipLevels: 1, ArraySize: 1,
		Format: dxgiFormatR8G8B8A8Unorm, SampleCount: 1, SampleQuality: 0,
		Usage: d3dUsageDefault, BindFlags: d3dBindRenderTarget,
	}
	if hr := d3dCall(r.device, d3dDevCreateTexture2D, uintptr(unsafe.Pointer(&finalDesc)), 0, uintptr(unsafe.Pointer(&r.finalColor))); d3dFailed(hr) {
		return fmt.Errorf("create finalColor: %#x", uint32(hr))
	}
	if hr := d3dCall(r.device, d3dDevCreateRenderTargetView, r.finalColor, uintptr(unsafe.Pointer(&resRTVDesc)), uintptr(unsafe.Pointer(&r.finalColorRTV))); d3dFailed(hr) {
		return fmt.Errorf("create finalColorRTV: %#x", uint32(hr))
	}
	stageDesc := d3dTexture2DDesc{
		Width: uint32(outW), Height: uint32(outH), MipLevels: 1, ArraySize: 1,
		Format: dxgiFormatR8G8B8A8Unorm, SampleCount: 1, SampleQuality: 0,
		Usage: d3dUsageStaging, CPUAccessFlags: d3dCPUAccessRead,
	}
	if hr := d3dCall(r.device, d3dDevCreateTexture2D, uintptr(unsafe.Pointer(&stageDesc)), 0, uintptr(unsafe.Pointer(&r.staging))); d3dFailed(hr) {
		return fmt.Errorf("create staging: %#x", uint32(hr))
	}

	r.w, r.h, r.pad = w, h, pad
	return nil
}

func (r *d3d11Renderer) ensureTexture(tex *image.NRGBA, rev uint64) error {
	if tex == nil {
		return nil
	}
	tw, th := tex.Rect.Dx(), tex.Rect.Dy()
	if r.coatTex != 0 && r.coatW == tw && r.coatH == th {
		if r.coatRev != rev {
			d3dCall(r.ctx, d3dCtxUpdateSubresource, r.coatTex, 0, 0, uintptr(unsafe.Pointer(&tex.Pix[0])), uintptr(tex.Stride), 0)
			r.coatRev = rev
		}
		return nil
	}
	d3dFree(&r.coatSRV)
	d3dFree(&r.coatTex)
	desc := d3dTexture2DDesc{
		Width: uint32(tw), Height: uint32(th), MipLevels: 1, ArraySize: 1,
		Format: dxgiFormatR8G8B8A8Unorm, SampleCount: 1, SampleQuality: 0,
		Usage: d3dUsageDefault, BindFlags: d3dBindShaderResource,
	}
	data := d3dSubresourceData{SysMem: uintptr(unsafe.Pointer(&tex.Pix[0])), SysMemPitch: uint32(tex.Stride)}
	if hr := d3dCall(r.device, d3dDevCreateTexture2D, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&r.coatTex))); d3dFailed(hr) {
		return fmt.Errorf("create coatTex: %#x", uint32(hr))
	}
	srvDesc := d3dSRVDesc{Format: dxgiFormatR8G8B8A8Unorm, ViewDimension: d3dSRVDimTex2D, MipLevels: 1}
	if hr := d3dCall(r.device, d3dDevCreateShaderResourceView, r.coatTex, uintptr(unsafe.Pointer(&srvDesc)), uintptr(unsafe.Pointer(&r.coatSRV))); d3dFailed(hr) {
		return fmt.Errorf("create coatSRV: %#x", uint32(hr))
	}
	r.coatW, r.coatH, r.coatRev = tw, th, rev
	return nil
}

func (r *d3d11Renderer) ensureKeyboard(g *nativeGPUFrame) error {
	if r.kbVB != 0 && r.kbLayoutRev == g.layoutRev {
		return nil
	}
	d3dFree(&r.kbVB)
	d3dFree(&r.kbIB)
	r.kbIndexCount = 0
	verts, indices := buildKeyboardGPUMesh(g.layout, g.leftMouse, g.keySpecs)
	m, err := r.uploadRawMesh(verts, indices)
	if err != nil {
		return err
	}
	r.kbVB, r.kbIB, r.kbIndexCount, r.kbLayoutRev = m.vb, m.ib, m.indexCount, g.layoutRev
	return nil
}

func (r *d3d11Renderer) uploadDynamic(verts []gpuVertex, indices []uint32) error {
	if len(verts) == 0 || len(indices) == 0 {
		return nil
	}
	if len(verts) > r.dynVertCap {
		d3dFree(&r.dynVB)
		capN := max(len(verts), 4096)
		desc := d3dBufferDesc{
			ByteWidth:      uint32(capN * int(unsafe.Sizeof(gpuVertex{}))),
			Usage:          d3dUsageDynamic,
			BindFlags:      d3dBindVertexBuffer,
			CPUAccessFlags: d3dCPUAccessWrite,
		}
		if hr := d3dCall(r.device, d3dDevCreateBuffer, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&r.dynVB))); d3dFailed(hr) {
			return fmt.Errorf("create dynVB: %#x", uint32(hr))
		}
		r.dynVertCap = capN
	}
	if len(indices) > r.dynIndexCap {
		d3dFree(&r.dynIB)
		capN := max(len(indices), 16384)
		desc := d3dBufferDesc{
			ByteWidth:      uint32(capN * 4),
			Usage:          d3dUsageDynamic,
			BindFlags:      d3dBindIndexBuffer,
			CPUAccessFlags: d3dCPUAccessWrite,
		}
		if hr := d3dCall(r.device, d3dDevCreateBuffer, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&r.dynIB))); d3dFailed(hr) {
			return fmt.Errorf("create dynIB: %#x", uint32(hr))
		}
		r.dynIndexCap = capN
	}
	var m d3dMapped
	if hr := d3dCall(r.ctx, d3dCtxMap, r.dynVB, 0, d3dMapWriteDiscard, 0, uintptr(unsafe.Pointer(&m))); d3dFailed(hr) {
		return fmt.Errorf("map dynVB: %#x", uint32(hr))
	}
	vBytes := len(verts) * int(unsafe.Sizeof(gpuVertex{}))
	copy(unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&m.Data))), vBytes), unsafe.Slice((*byte)(unsafe.Pointer(&verts[0])), vBytes))
	d3dCall(r.ctx, d3dCtxUnmap, r.dynVB, 0)

	if hr := d3dCall(r.ctx, d3dCtxMap, r.dynIB, 0, d3dMapWriteDiscard, 0, uintptr(unsafe.Pointer(&m))); d3dFailed(hr) {
		return fmt.Errorf("map dynIB: %#x", uint32(hr))
	}
	iBytes := len(indices) * 4
	copy(unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&m.Data))), iBytes), unsafe.Slice((*byte)(unsafe.Pointer(&indices[0])), iBytes))
	d3dCall(r.ctx, d3dCtxUnmap, r.dynIB, 0)
	return nil
}

func (r *d3d11Renderer) cullState(cull int8) uintptr {
	switch cull {
	case 1:
		return r.rsCullFront
	case -1:
		return r.rsCullBack
	default:
		return r.rsCullNone
	}
}

func (r *d3d11Renderer) render(job *nativeJob) error {
	if r == nil || r.device == 0 {
		return errors.New("d3d11 renderer unavailable")
	}
	g := &job.gpu
	width, height := job.w+2*job.pad, job.h+2*job.pad
	if job.out == nil || job.out.Rect.Dx() != width || job.out.Rect.Dy() != height {
		job.out = image.NewRGBA(image.Rect(0, 0, width, height))
	}
	if err := r.ensureTargets(job.w, job.h, job.pad); err != nil {
		return err
	}
	if err := r.ensureTexture(g.texture, g.textureRev); err != nil {
		return err
	}
	if err := r.ensureKeyboard(g); err != nil {
		return err
	}
	if err := r.uploadDynamic(g.dynVerts, g.dynIndices); err != nil {
		return err
	}

	ctx := r.ctx
	var nilSRV [1]uintptr
	d3dCall(ctx, d3dCtxPSSetShaderResources, 0, 1, uintptr(unsafe.Pointer(&nilSRV[0])))

	// Bind 4x MSAA Color + Depth targets.
	rtv := r.msaaColorRTV
	d3dCall(ctx, d3dCtxOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&rtv)), r.msaaDepthDSV)
	vp := d3dViewport{Width: float32(job.w), Height: float32(job.h), MinDepth: 0, MaxDepth: 1}
	d3dCall(ctx, d3dCtxRSSetViewports, 1, uintptr(unsafe.Pointer(&vp)))

	var zeroColor [4]float32
	d3dCall(ctx, d3dCtxClearRenderTargetView, r.msaaColorRTV, uintptr(unsafe.Pointer(&zeroColor[0])))

	// Pass 0: Clear 4x MSAA depth buffer to 0.0 via fullscreen triangle (avoids float-register ABI).
	d3dCall(ctx, d3dCtxOMSetBlendState, r.bsNoColor, uintptr(unsafe.Pointer(&zeroColor[0])), 0xffffffff)
	d3dCall(ctx, d3dCtxOMSetDepthStencilState, r.dsDepthAlways, 0)
	d3dCall(ctx, d3dCtxRSSetState, r.rsCullNone)
	d3dCall(ctx, d3dCtxIASetInputLayout, 0)
	d3dCall(ctx, d3dCtxIASetPrimitiveTopology, d3dTopologyTriangleList)
	d3dCall(ctx, d3dCtxVSSetShader, r.vsFull, 0, 0)
	d3dCall(ctx, d3dCtxPSSetShader, r.psDepthZero, 0, 0)
	d3dCall(ctx, d3dCtxDraw, 3, 0)

	// Pass 1: 3D Scene (4x MSAA, Reverse-Z depth test).
	cam := g.camera
	frameCB := d3dCBFrame{
		Eye:        [4]float32{float32(cam.eye.x), float32(cam.eye.y), float32(cam.eye.z), 0},
		Right:      [4]float32{float32(cam.right.x), float32(cam.right.y), float32(cam.right.z), 0},
		Up:         [4]float32{float32(cam.up.x), float32(cam.up.y), float32(cam.up.z), 0},
		Forward:    [4]float32{float32(cam.forward.x), float32(cam.forward.y), float32(cam.forward.z), 0},
		ProjParams: [4]float32{float32(2 * cam.focal / cam.width), float32(2 * cam.focal / cam.height), d3dReverseZNear, 0},
	}
	d3dCall(ctx, d3dCtxUpdateSubresource, r.cbFrame, 0, 0, uintptr(unsafe.Pointer(&frameCB)), 0, 0)

	var keyBuf [gpuMaxKeys]gpuKeyDraw
	copy(keyBuf[:], g.keys)
	d3dCall(ctx, d3dCtxUpdateSubresource, r.cbKeys, 0, 0, uintptr(unsafe.Pointer(&keyBuf[0])), 0, 0)

	d3dCall(ctx, d3dCtxOMSetBlendState, r.bsOpaque, uintptr(unsafe.Pointer(&zeroColor[0])), 0xffffffff)
	d3dCall(ctx, d3dCtxOMSetDepthStencilState, r.dsDepthGreater, 0)
	d3dCall(ctx, d3dCtxIASetInputLayout, r.layout)
	d3dCall(ctx, d3dCtxVSSetShader, r.vsScene, 0, 0)
	d3dCall(ctx, d3dCtxPSSetShader, r.psScene, 0, 0)

	vsCBs := [3]uintptr{r.cbFrame, r.cbDraw, r.cbKeys}
	d3dCall(ctx, d3dCtxVSSetConstantBuffers, 0, 3, uintptr(unsafe.Pointer(&vsCBs[0])))
	psCBs := [1]uintptr{r.cbDraw}
	d3dCall(ctx, d3dCtxPSSetConstantBuffers, 1, 1, uintptr(unsafe.Pointer(&psCBs[0])))
	if r.coatSRV != 0 {
		srvs := [1]uintptr{r.coatSRV}
		d3dCall(ctx, d3dCtxPSSetShaderResources, 0, 1, uintptr(unsafe.Pointer(&srvs[0])))
	}
	samps := [1]uintptr{r.samplerLinear}
	d3dCall(ctx, d3dCtxPSSetSamplers, 0, 1, uintptr(unsafe.Pointer(&samps[0])))

	stride := uint32(unsafe.Sizeof(gpuVertex{}))
	offset := uint32(0)

	// 1a. Body mesh (static VB/IB + bodyDeform in VS).
	bodyDraw := d3dCBDraw{
		BodyDeform:  [4]float32{g.bodyScale[0], g.bodyScale[1], g.bodyScale[2], g.sx},
		BodyDeform2: [4]float32{g.fwd, 1, 0, 0},
		Color:       [4]float32{1, 1, 1, 1},
	}
	d3dCall(ctx, d3dCtxUpdateSubresource, r.cbDraw, 0, 0, uintptr(unsafe.Pointer(&bodyDraw)), 0, 0)
	d3dCall(ctx, d3dCtxRSSetState, r.rsCullBack)
	vb := r.meshes[gpuMeshBody].vb
	d3dCall(ctx, d3dCtxIASetVertexBuffers, 0, 1, uintptr(unsafe.Pointer(&vb)), uintptr(unsafe.Pointer(&stride)), uintptr(unsafe.Pointer(&offset)))
	d3dCall(ctx, d3dCtxIASetIndexBuffer, r.meshes[gpuMeshBody].ib, dxgiFormatR32Uint, 0)
	d3dCall(ctx, d3dCtxDrawIndexed, uintptr(r.meshes[gpuMeshBody].indexCount), 0, 0)

	// 1b. Static spheres & ears.
	boundMesh := int(gpuMeshBody)
	for _, item := range g.draws {
		mIdx := int(item.mesh)
		if mIdx != boundMesh {
			vb = r.meshes[mIdx].vb
			d3dCall(ctx, d3dCtxIASetVertexBuffers, 0, 1, uintptr(unsafe.Pointer(&vb)), uintptr(unsafe.Pointer(&stride)), uintptr(unsafe.Pointer(&offset)))
			d3dCall(ctx, d3dCtxIASetIndexBuffer, r.meshes[mIdx].ib, dxgiFormatR32Uint, 0)
			boundMesh = mIdx
		}
		cb := d3dCBDraw{
			Row0:        [4]float32{item.mat[0], item.mat[1], item.mat[2], item.mat[3]},
			Row1:        [4]float32{item.mat[4], item.mat[5], item.mat[6], item.mat[7]},
			Row2:        [4]float32{item.mat[8], item.mat[9], item.mat[10], item.mat[11]},
			BodyDeform2: [4]float32{0, 0, item.texHalf, 0},
			Color:       item.color,
		}
		d3dCall(ctx, d3dCtxUpdateSubresource, r.cbDraw, 0, 0, uintptr(unsafe.Pointer(&cb)), 0, 0)
		d3dCall(ctx, d3dCtxRSSetState, r.cullState(item.cull))
		d3dCall(ctx, d3dCtxDrawIndexed, uintptr(r.meshes[mIdx].indexCount), 0, 0)
	}

	// 1c. Keyboard (single static VB/IB + cbKeys per-key offset & glow color).
	if r.kbIndexCount > 0 {
		kbCB := d3dCBDraw{
			Row0:        [4]float32{1, 0, 0, 0},
			Row1:        [4]float32{0, 1, 0, 0},
			Row2:        [4]float32{0, 0, 1, 0},
			BodyDeform2: [4]float32{0, 0, -1, 1},
			Color:       [4]float32{1, 1, 1, 1},
		}
		d3dCall(ctx, d3dCtxUpdateSubresource, r.cbDraw, 0, 0, uintptr(unsafe.Pointer(&kbCB)), 0, 0)
		d3dCall(ctx, d3dCtxRSSetState, r.rsCullBack)
		vb = r.kbVB
		d3dCall(ctx, d3dCtxIASetVertexBuffers, 0, 1, uintptr(unsafe.Pointer(&vb)), uintptr(unsafe.Pointer(&stride)), uintptr(unsafe.Pointer(&offset)))
		d3dCall(ctx, d3dCtxIASetIndexBuffer, r.kbIB, dxgiFormatR32Uint, 0)
		d3dCall(ctx, d3dCtxDrawIndexed, uintptr(r.kbIndexCount), 0, 0)
	}

	// 1d. Dynamic meshes (tail, front arms, head patches).
	if len(g.dynDraws) > 0 && r.dynVB != 0 {
		dynCB := d3dCBDraw{
			Row0:        [4]float32{1, 0, 0, 0},
			Row1:        [4]float32{0, 1, 0, 0},
			Row2:        [4]float32{0, 0, 1, 0},
			BodyDeform2: [4]float32{0, 0, -1, 1},
			Color:       [4]float32{1, 1, 1, 1},
		}
		d3dCall(ctx, d3dCtxUpdateSubresource, r.cbDraw, 0, 0, uintptr(unsafe.Pointer(&dynCB)), 0, 0)
		vb = r.dynVB
		d3dCall(ctx, d3dCtxIASetVertexBuffers, 0, 1, uintptr(unsafe.Pointer(&vb)), uintptr(unsafe.Pointer(&stride)), uintptr(unsafe.Pointer(&offset)))
		d3dCall(ctx, d3dCtxIASetIndexBuffer, r.dynIB, dxgiFormatR32Uint, 0)
		for _, dd := range g.dynDraws {
			d3dCall(ctx, d3dCtxRSSetState, r.cullState(dd.cull))
			d3dCall(ctx, d3dCtxDrawIndexed, uintptr(dd.indexCount), uintptr(dd.indexStart), 0)
		}
	}

	// Resolve 4x MSAA Color -> resolvedColor (premultiplied RGBA).
	d3dCall(ctx, d3dCtxOMSetRenderTargets, 0, 0, 0)
	d3dCall(ctx, d3dCtxResolveSubresource, r.resolvedColor, 0, r.msaaColor, 0, dxgiFormatR8G8B8A8Unorm)

	// Pass 2: Analytic anti-aliased whiskers against 4x MSAA depth buffer.
	if len(g.strokes) > 0 {
		rtv = r.resolvedColorRTV
		d3dCall(ctx, d3dCtxOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&rtv)), 0)
		d3dCall(ctx, d3dCtxOMSetDepthStencilState, r.dsOff, 0)
		d3dCall(ctx, d3dCtxOMSetBlendState, r.bsPremulOver, uintptr(unsafe.Pointer(&zeroColor[0])), 0xffffffff)
		d3dCall(ctx, d3dCtxRSSetState, r.rsCullNone)
		d3dCall(ctx, d3dCtxIASetInputLayout, 0)
		d3dCall(ctx, d3dCtxIASetPrimitiveTopology, d3dTopologyTriangleStrip)
		d3dCall(ctx, d3dCtxVSSetShader, r.vsWhisker, 0, 0)
		d3dCall(ctx, d3dCtxPSSetShader, r.psWhisker, 0, 0)
		wCBs := [1]uintptr{r.cbWhisker}
		d3dCall(ctx, d3dCtxVSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&wCBs[0])))
		d3dCall(ctx, d3dCtxPSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&wCBs[0])))
		dSRVs := [1]uintptr{r.msaaDepthSRV}
		d3dCall(ctx, d3dCtxPSSetShaderResources, 0, 1, uintptr(unsafe.Pointer(&dSRVs[0])))

		for _, st := range g.strokes {
			if len(st.Points) != 17 {
				continue
			}
			bx0, by0 := float32(job.w), float32(job.h)
			bx1, by1 := float32(-1), float32(-1)
			maxRad := float32(0)
			var wcb d3dCBWhisker
			for k, pt := range st.Points {
				if pt.X < bx0 {
					bx0 = pt.X
				}
				if pt.Y < by0 {
					by0 = pt.Y
				}
				if pt.X > bx1 {
					bx1 = pt.X
				}
				if pt.Y > by1 {
					by1 = pt.Y
				}
				if pt.Radius > maxRad {
					maxRad = pt.Radius
				}
				wcb.Pts[k] = [4]float32{pt.X, pt.Y, pt.Z * d3dReverseZNear, pt.Radius}
			}
			margin := maxRad + 1.0
			ix0 := float32(max(0, int(math.Floor(float64(bx0-margin)))))
			iy0 := float32(max(0, int(math.Floor(float64(by0-margin)))))
			ix1 := float32(min(job.w, int(math.Ceil(float64(bx1+margin)))+1))
			iy1 := float32(min(job.h, int(math.Ceil(float64(by1+margin)))+1))
			if ix0 >= ix1 || iy0 >= iy1 {
				continue
			}
			wcb.Bounds = [4]float32{ix0, iy0, ix1, iy1}
			wcb.Viewport = [4]float32{float32(job.w), float32(job.h), st.SplitT, 17}
			wcb.InnerColor = colorFloat4(st.InnerColor)
			wcb.OuterColor = colorFloat4(st.OuterColor)
			d3dCall(ctx, d3dCtxUpdateSubresource, r.cbWhisker, 0, 0, uintptr(unsafe.Pointer(&wcb)), 0, 0)
			d3dCall(ctx, d3dCtxDraw, 4, 0)
		}
		// Unbind depth SRV to prevent simultaneous DSV/SRV hazard on the next frame.
		d3dCall(ctx, d3dCtxPSSetShaderResources, 0, 1, uintptr(unsafe.Pointer(&nilSRV[0])))
	}

	// Pass 3: Circular outline or direct copy into final/staging.
	var copySrc uintptr
	if job.outline > 0 {
		inner := int32(job.outline)
		fraction := float32(job.outline - float64(inner))
		reach := inner
		if fraction > 0 {
			reach++
		}
		ocb := d3dCBOutline{
			W:        int32(job.w),
			H:        int32(job.h),
			Pad:      int32(job.pad),
			Inner:    inner,
			Reach:    reach,
			Fraction: fraction,
		}
		d3dCall(ctx, d3dCtxUpdateSubresource, r.cbOutline, 0, 0, uintptr(unsafe.Pointer(&ocb)), 0, 0)
		rtv = r.finalColorRTV
		d3dCall(ctx, d3dCtxOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&rtv)), 0)
		vpFinal := d3dViewport{Width: float32(width), Height: float32(height), MinDepth: 0, MaxDepth: 1}
		d3dCall(ctx, d3dCtxRSSetViewports, 1, uintptr(unsafe.Pointer(&vpFinal)))
		d3dCall(ctx, d3dCtxOMSetBlendState, r.bsOpaque, uintptr(unsafe.Pointer(&zeroColor[0])), 0xffffffff)
		d3dCall(ctx, d3dCtxOMSetDepthStencilState, r.dsOff, 0)
		d3dCall(ctx, d3dCtxRSSetState, r.rsCullNone)
		d3dCall(ctx, d3dCtxIASetInputLayout, 0)
		d3dCall(ctx, d3dCtxIASetPrimitiveTopology, d3dTopologyTriangleList)
		d3dCall(ctx, d3dCtxVSSetShader, r.vsFull, 0, 0)
		d3dCall(ctx, d3dCtxPSSetShader, r.psOutline, 0, 0)
		oCBs := [1]uintptr{r.cbOutline}
		d3dCall(ctx, d3dCtxPSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&oCBs[0])))
		rSRVs := [1]uintptr{r.resolvedColorSRV}
		d3dCall(ctx, d3dCtxPSSetShaderResources, 0, 1, uintptr(unsafe.Pointer(&rSRVs[0])))
		d3dCall(ctx, d3dCtxDraw, 3, 0)
		d3dCall(ctx, d3dCtxPSSetShaderResources, 0, 1, uintptr(unsafe.Pointer(&nilSRV[0])))
		copySrc = r.finalColor
	} else if job.pad == 0 {
		d3dCall(ctx, d3dCtxOMSetRenderTargets, 0, 0, 0)
		copySrc = r.resolvedColor
	} else {
		d3dCall(ctx, d3dCtxOMSetRenderTargets, 0, 0, 0)
		d3dCall(ctx, d3dCtxClearRenderTargetView, r.finalColorRTV, uintptr(unsafe.Pointer(&zeroColor[0])))
		d3dCall(ctx, d3dCtxCopySubresourceRegion, r.finalColor, 0, uintptr(job.pad), uintptr(job.pad), 0, r.resolvedColor, 0, 0)
		copySrc = r.finalColor
	}

	// Read back premultiplied RGBA8 into job.out.Pix.
	d3dCall(ctx, d3dCtxCopyResource, r.staging, copySrc)
	var mapped d3dMapped
	if hr := d3dCall(ctx, d3dCtxMap, r.staging, 0, d3dMapRead, 0, uintptr(unsafe.Pointer(&mapped))); d3dFailed(hr) {
		return fmt.Errorf("map staging: %#x", uint32(hr))
	}
	rowBytes := width * 4
	if int(mapped.RowPitch) == rowBytes {
		src := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&mapped.Data))), height*rowBytes)
		copy(job.out.Pix, src)
	} else {
		for y := 0; y < height; y++ {
			addr := mapped.Data + uintptr(y)*uintptr(mapped.RowPitch)
			src := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&addr))), rowBytes)
			copy(job.out.Pix[y*job.out.Stride:y*job.out.Stride+rowBytes], src)
		}
	}
	d3dCall(ctx, d3dCtxUnmap, r.staging, 0)
	return nil
}

func (r *d3d11Renderer) releaseTargets() {
	d3dFree(&r.staging)
	d3dFree(&r.finalColorRTV)
	d3dFree(&r.finalColor)
	d3dFree(&r.resolvedColorSRV)
	d3dFree(&r.resolvedColorRTV)
	d3dFree(&r.resolvedColor)
	d3dFree(&r.msaaDepthSRV)
	d3dFree(&r.msaaDepthDSV)
	d3dFree(&r.msaaDepth)
	d3dFree(&r.msaaColorRTV)
	d3dFree(&r.msaaColor)
	r.w, r.h, r.pad = 0, 0, 0
}

func (r *d3d11Renderer) release() {
	if r == nil {
		return
	}
	if r.ctx != 0 {
		d3dCall(r.ctx, d3dCtxClearState)
		d3dCall(r.ctx, d3dCtxFlush)
	}
	r.releaseTargets()
	d3dFree(&r.coatSRV)
	d3dFree(&r.coatTex)
	d3dFree(&r.dynIB)
	d3dFree(&r.dynVB)
	d3dFree(&r.kbIB)
	d3dFree(&r.kbVB)
	for i := range r.meshes {
		d3dFree(&r.meshes[i].ib)
		d3dFree(&r.meshes[i].vb)
	}
	d3dFree(&r.cbOutline)
	d3dFree(&r.cbWhisker)
	d3dFree(&r.cbKeys)
	d3dFree(&r.cbDraw)
	d3dFree(&r.cbFrame)
	d3dFree(&r.samplerLinear)
	d3dFree(&r.bsPremulOver)
	d3dFree(&r.bsNoColor)
	d3dFree(&r.bsOpaque)
	d3dFree(&r.dsOff)
	d3dFree(&r.dsDepthAlways)
	d3dFree(&r.dsDepthGreater)
	d3dFree(&r.rsCullBack)
	d3dFree(&r.rsCullFront)
	d3dFree(&r.rsCullNone)
	d3dFree(&r.layout)
	d3dFree(&r.psOutline)
	d3dFree(&r.psWhisker)
	d3dFree(&r.vsWhisker)
	d3dFree(&r.psDepthZero)
	d3dFree(&r.vsFull)
	d3dFree(&r.psScene)
	d3dFree(&r.vsScene)
	d3dFree(&r.ctx)
	d3dFree(&r.device)
}
