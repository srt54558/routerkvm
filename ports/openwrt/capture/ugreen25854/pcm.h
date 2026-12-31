// Fixed UAC1 48 kHz stereo S16LE endpoint, qualified by broker descriptor gate.
// Native usbfs ISO IN, no ALSA modules, decode, resample, or system configuration.
struct iso_packet {u32 length,actual,status;};
struct iso_urb {u8 type,endpoint;int status;u32 flags;void *buffer;int len,actual,start,packets,errors;u32 signr;void *context;struct iso_packet desc[16];};
_Static_assert(__builtin_offsetof(struct iso_urb,desc)==56,"arm64 USBDEVFS ABI");
static struct iso_urb urbs[4]; static u8 pcm[4][16*192];
// One readiness byte precedes raw PCM. No successful status until the first
// non-empty transfer. Failure codes here match service/audio.go.
static int pcm_ready;
static int pcm_start(void){
 int iface=3; int r=ioc(0x8004550f,&iface); if(r<0)return r==-16?2:6; // never detach a bound driver
 struct {unsigned iface,alt;} alt={3,1}; if(ioc(0x80085504,&alt)<0)return 7;
 // Single discrete UAC1 sampling frequency; endpoint advertises freq control.
 u8 freq[]={0x80,0xbb,0x00};struct {u8 type,req;u16 value,index,len;u32 timeout;void *p;} set={0x22,1,0x100,0x83,3,1000,freq};
 if(ioc(0xc0185500,&set)!=3)return 8;
 for(int k=0;k<4;k++){
  struct iso_urb *u=&urbs[k];u->type=0;u->endpoint=0x83;u->flags=2;
  u->buffer=pcm[k];u->len=sizeof(pcm[k]);u->packets=16;
  for(int j=0;j<16;j++)u->desc[j].length=192;
  if(ioc(0x8038550a,u)<0)return 9;
 }
 unsigned consecutive_empty = 0, packet_errors = 0;
 for(;;){
  struct iso_urb *u=0;if(ioc(0x4008550c,&u)<0)return 10;
  int k=0;while(k<4&&u!=&urbs[k])k++;if(k==4||u->status)return 10;
  unsigned total=0;
  for(int j=0;j<16;j++){unsigned n=u->desc[j].actual;if(n>192||(n%4))return 10;
   if(u->desc[j].status)packet_errors++;
   if(!u->desc[j].status&&n){if(total!=192u*(unsigned)j)for(unsigned i=0;i<n;i++)pcm[k][total+i]=pcm[k][192*j+i]; total+=n;}
   u->desc[j].actual=0;u->desc[j].status=0;}
  if(total){consecutive_empty=packet_errors=0;if(!pcm_ready){u8 ok=0;out(1,&ok,1);pcm_ready=1;}out(1,pcm[k],total);} // one write per URB, not one per millisecond
  if(!total && ++consecutive_empty >= 200) return packet_errors ? 11 : 12;
  u->status=0;u->actual=0;u->errors=0;
  if(ioc(0x8038550a,u)<0)return 9;
 }
}

static int pcm48(void) {
 int rc = pcm_start();
 if (!pcm_ready) { u8 status=(u8)rc; out(1,&status,1); }
 return rc;
}
