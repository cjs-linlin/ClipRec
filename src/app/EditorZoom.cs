using System;
using System.Windows;
using System.Windows.Media;

// Coefficients and raster rules are compiled by Go. This evaluator has no
// independent event pairing, zoom multiplier, transition duration or easing.
public sealed class ClipRecZoomPhase {
    public double Start, End, Origin;
    public double[] S, TX, TY;
    public static double Decode(string bits) {
        if(bits==null || bits.Length!=16) throw new ArgumentException("Invalid binary64 zoom number.");
        return BitConverter.Int64BitsToDouble(unchecked((long)Convert.ToUInt64(bits,16)));
    }
    public static ClipRecZoomPhase FromBinary64(string[] bits) {
        if(bits==null || bits.Length!=15) throw new ArgumentException("Missing exact zoom coefficients.");
        ClipRecZoomPhase p=new ClipRecZoomPhase();
        p.Start=Decode(bits[0]);p.End=Decode(bits[1]);p.Origin=Decode(bits[2]);
        p.S=new double[4];p.TX=new double[4];p.TY=new double[4];
        for(int i=0;i<4;i++){p.S[i]=Decode(bits[3+i]);p.TX[i]=Decode(bits[7+i]);p.TY[i]=Decode(bits[11+i]);}
        return p;
    }
}
public sealed class ClipRecZoomModel {
    readonly ClipRecZoomPhase[] phases;
    readonly double epsilon, quantum;
    public readonly double Width, Height, Duration;
    public bool HasZoom { get { return phases.Length > 0; } }
    public ClipRecZoomModel(double width, double height, double duration, double epsilon, double quantum, ClipRecZoomPhase[] phases) {
        if (width < 2 || height < 2 || epsilon <= 0 || quantum != 2 || phases == null) throw new ArgumentException("Invalid zoom program.");
        this.Width=width; this.Height=height; this.Duration=duration; this.epsilon=epsilon; this.quantum=quantum;
        this.phases=(ClipRecZoomPhase[])phases.Clone();
        foreach (ClipRecZoomPhase p in this.phases) {
            if (p.S == null || p.TX == null || p.TY == null || p.S.Length!=4 || p.TX.Length!=4 || p.TY.Length!=4 || p.End < p.Start) throw new ArgumentException("Invalid zoom phase.");
        }
    }
    static double Poly(double[] c,double dt) { return ((c[3]*dt+c[2])*dt+c[1])*dt+c[0]; }
    static double Clamp(double x) { return Math.Max(0,Math.Min(1,x)); }
    public Matrix Evaluate(double seconds) {
        int lo=0,hi=phases.Length-1,at=-1;
        while(lo<=hi){int mid=lo+(hi-lo)/2;if(phases[mid].Start<=seconds){at=mid;lo=mid+1;}else hi=mid-1;}
        if(at<0 || seconds>Duration || (seconds>=phases[at].End && !(at==phases.Length-1 && seconds==Duration))) return Matrix.Identity;
        ClipRecZoomPhase p=phases[at]; double dt=seconds-p.Origin;
        double s=Poly(p.S,dt),tx=Poly(p.TX,dt),ty=Poly(p.TY,dt);
        if(s<=1+epsilon) return Matrix.Identity;
        double w=quantum*Math.Ceiling(Width*s/quantum),h=quantum*Math.Ceiling(Height*s/quantum);
        double x=Math.Floor((w-Width)*Clamp(-tx/(s-1))+0.5),y=Math.Floor((h-Height)*Clamp(-ty/(s-1))+0.5);
        return new Matrix(w/Width,0,0,h/Height,-x/Width,-y/Height);
    }
}
