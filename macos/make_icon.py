import math,struct,zlib,sys
# Original vector-like dark indigo record / spectral motif, supersampled via
# a 1024px master. Transparent corners match a macOS application icon.
N=1024
def clamp(v,a=0,b=1):return min(b,max(a,v))
def mix(a,b,t):return tuple(int(x+(y-x)*t) for x,y in zip(a,b))
def rounded(x,y,cx,cy,hw,hh,r):
    qx=abs(x-cx)-(hw-r);qy=abs(y-cy)-(hh-r)
    return math.hypot(max(qx,0),max(qy,0))+min(max(qx,qy),0)-r
bars=[.17,.29,.45,.67,.91,.76,.53,.84,.64,.40,.25,.13]
colors=[(71,216,237),(76,173,255),(136,120,255),(204,105,242),(253,126,185),(255,190,103)]
raw=bytearray()
for iy in range(N):
    raw.append(0);y=(iy+.5)/N
    for ix in range(N):
        x=(ix+.5)/N
        d=rounded(x,y,.5,.5,.445,.445,.19)
        alpha=int(255*clamp(.5-d*N))
        if not alpha:raw.extend((0,0,0,0));continue
        c=mix((36,47,82),(9,14,32),y)
        r=math.hypot(x-.5,y-.49)
        if r<.345:
            t=clamp(r/.345)
            c=mix((31,39,65),(12,17,33),t)
            ring=(.5+.5*math.cos(r*470))*.12
            c=mix(c,(105,130,190),ring)
            if abs(r-.345)<.003:c=mix(c,(91,127,201),.8)
        if r<.102:c=mix((61,96,164),(100,87,193),clamp(y))
        if r<.021:c=(9,14,32)
        for k,h in enumerate(bars):
            bx=.23+k*.049
            if abs(x-bx)>.019:continue
            bh=.40*h
            bd=rounded(x,y,bx,.50,.014,bh/2+.011,.012)
            if bd<.001:
                t=clamp((k/(len(bars)-1))*(len(colors)-1));j=min(len(colors)-2,int(t))
                c=mix(c,mix(colors[j],colors[j+1],t-j),clamp(.5-bd*N))
        raw.extend((*c,alpha))
def chunk(t,d):return struct.pack(">I",len(d))+t+d+struct.pack(">I",zlib.crc32(t+d)&0xffffffff)
with open(sys.argv[1],"wb") as f:f.write(b"\x89PNG\r\n\x1a\n"+chunk(b"IHDR",struct.pack(">IIBBBBB",N,N,8,6,0,0,0))+chunk(b"IDAT",zlib.compress(raw,6))+chunk(b"IEND",b""))
