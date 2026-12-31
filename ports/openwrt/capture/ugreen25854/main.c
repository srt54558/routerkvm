// Tiny ARM64 Linux USB capture helper. Only claims the 1de1:f105 video interface.
// Direct system calls keep this independent of the router's C library and V4L2.
typedef unsigned char u8;
typedef unsigned short u16;
typedef unsigned int u32;
static long call(long num,long a,long b,long c,long d) {
 register long x0 asm("x0")=a,x1 asm("x1")=b,x2 asm("x2")=c,x3 asm("x3")=d,x8 asm("x8")=num;
 asm volatile("svc 0":"+r"(x0):"r"(x1),"r"(x2),"r"(x3),"r"(x8):"memory","cc");
 return x0;
}
static void out(int fd,const void *ptr,int size){
 const u8 *p=ptr; while(size>0){ long r=call(64,fd,(long)p,size,0); if(r<=0)call(93,1,0,0,0); p+=r;size-=r;}
}
static void logn(const char *msg,long val){
 char b[32];int n=0,i=32;while(msg[n]) n++;out(2,msg,n);
 b[--i]='\n';int neg=val<0; if(neg) val=-val; do{b[--i]='0'+val%10;val/=10;}while(val);if(neg)b[--i]='-';out(2,b+i,32-i);
}
// UVC 1.0, interface 1. The 25854 sends JPEG across multiple bulk reads.
// The private usbfs file descriptor releases the interface on process exit.
static int fd,video_iface=1,video_ep=0x81;
static u8 probe[26],buf[1024*1024],frame[4200000];
static int ioc(long op,void *arg){return call(29,fd,op,(long)arg,0);}
static int ctrl(int get,int sel){
 struct {u8 type,req;u16 value,index,len;u32 timeout;void *p;} c={get?0xa1:0x21,get?0x81:1,sel<<8,video_iface,26,1500,probe};
 return ioc(0xc0185500,&c);
}
static u32 number(const char *s,u32 max){
 u32 x=0;if(!s||!*s)return 0;
 while(*s){if(*s<'0'||*s>'9'||x>(max-(u32)(*s-'0'))/10)return 0;x=x*10+(*s++-'0');}
 return x;
}
#ifndef CLASS_BULK
#include "pcm.h"
#endif
static int run(char **argv){
 // The privileged broker opens only the allowlisted usbfs node, then runs this
 // helper as a separate, unprivileged user with just that device on fd 3.
 fd=3;
#ifdef CLASS_BULK
 if(!argv[1]||!argv[2]||!argv[3]||!argv[4]||!argv[5]||!argv[6]||!argv[7]||argv[8])return 9;
 unsigned vid=number(argv[4],65535),pid=number(argv[5],65535);video_iface=number(argv[6],255);video_ep=number(argv[7],255);
 if(!vid||!pid||(video_ep&0xf0)!=0x80||!(video_ep&15)||call(63,fd,(long)buf,18,0)!=18 || (unsigned)(buf[8]|(buf[9]<<8))!=vid||(unsigned)(buf[10]|(buf[11]<<8))!=pid)return 2;
#else
 if(call(63,fd,(long)buf,18,0)!=18 || buf[8]!=0xe1 || buf[9]!=0x1d || buf[10]!=5 || buf[11]!=0xf1)return 2;
 if(argv[1] && !argv[2] && argv[1][0]=='p'&&argv[1][1]=='c'&&argv[1][2]=='m'&&argv[1][3]=='4'&&argv[1][4]=='8'&&!argv[1][5])return pcm48();
 if(!argv[1]||!argv[2]||!argv[3]||argv[4])return 9;
#endif
 u32 fmt=number(argv[1],255),idx=number(argv[2],255),t=number(argv[3],10000000);
 if(!fmt||!idx||t<166666)return 9;
 int iface=video_iface,r=ioc(0x8004550f,&iface);
 if(r<0){logn("claim ",r);return 3;}
 probe[0]=1;probe[2]=fmt;probe[3]=idx;for(int j=0;j<4;j++) probe[4+j]=t>>(8*j);
 r=ctrl(0,1);if(r!=26){logn("set probe ",r);return 4;}
 r=ctrl(1,1);if(r!=26){logn("get probe ",r);return 5;}
 u32 negotiated=probe[4]|(probe[5]<<8)|(probe[6]<<16)|((u32)probe[7]<<24);
 // Some cameras round the 100-ns interval by one unit. Report what the
 // camera returned, but never silently accept a different operating mode.
 if(probe[2]!=fmt||probe[3]!=idx||negotiated+1<t||negotiated>t+1)return 9;
 unsigned max=probe[22]|(probe[23]<<8)|(probe[24]<<16)|((u32)probe[25]<<24);
 logn("frame index ",probe[3]);logn("max payload ",max);
 unsigned part=(max>=512 && max<=sizeof(buf))?max:16384;
 r=ctrl(0,2);if(r!=26){logn("commit ",r);return 6;}
 // Reserved frame marker followed by the device-confirmed frame interval.
 u8 ack[]={255,255,255,255,negotiated>>24,negotiated>>16,negotiated>>8,negotiated};out(1,ack,8);
 int continuation=0,fl=0,n=0,frames=0,old=-1,limit=0;

 for(unsigned i=0;!limit||frames<limit;i++){
  struct {u32 ep,len,timeout;void *data;} b={video_ep,part,2000,buf};
  r=ioc(0xc0185502,&b);if(r<0){if(r==-110){
   // During a mode change the adapter can pause for several seconds.
   // Keep the commit, discard partial data. The broker bounds the wait.
   continuation=0;n=0;continue;
  }logn("USB read error ",r);return 8;}
  
  int off=0;
  if(!continuation){
   if(r<2)continue;
   off=buf[0];fl=buf[1];
   if(off<2 || off>r || off>64) {n=0;continue;}
  }
  continuation=((unsigned)r==part && part<max);
  if((fl&1)!=old){n=0;old=fl&1;}
  if((fl&64)||(unsigned)(n+r-off)>sizeof(frame)){n=0;continue;}
  for(int j=off;j<r;j++)frame[n++]=buf[j];
  if(!continuation && (fl&2)){
   if(n>=4 && frame[0]==255 && frame[1]==216 && frame[n-2]==255 && frame[n-1]==217){
    if(!frames)logn("first jpeg ",n);
    u8 len[4]={(u8)(n>>24),(u8)(n>>16),(u8)(n>>8),(u8)n};
    out(1,len,4); out(1,frame,n); frames++;
   } else if(i==100) logn("waiting for complete JPEG, last frame size ",n);
   n=0;
  }
 }
 ioc(0x80045510,&iface);logn("frames ",frames);return 0;
}
__attribute__((used)) void main_start(char **argv){int rc=run(argv);call(93,rc,0,0,0);}
asm(".global _start\n_start:\nadd x0,sp,#8\nbl main_start\n");
