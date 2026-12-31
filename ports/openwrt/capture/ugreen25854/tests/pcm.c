/* Host-only control-flow/ABI regression test. No USB calls, device or files. */
#include <assert.h>
#include <stddef.h>
#include <string.h>
typedef unsigned char u8;
typedef unsigned int u32;
typedef unsigned short u16;
static int ioc(long, void *);
static void out(int,const void *,int);
#include "../pcm.h"

enum scenario { OK, BUSY, ALT, FREQ, SUBMIT, EMPTY, ERRORS };
static enum scenario test;
static int submitted, reaped, status, samples;
static int ioc(long cmd,void *arg) {
 if (cmd==0x8004550f) return test==BUSY ? -16 : 0;
 if (cmd==0x80085504) return test==ALT ? -1 : 0;
 if (cmd==0xc0185500) return test==FREQ ? -1 : 3;
 if (cmd==0x8038550a) {
  struct iso_urb *u=arg;
  assert(u->endpoint==0x83 && u->type==0 && u->flags==2);
  assert(u->packets==16 && u->len==16*192);
  submitted++;
  return test==SUBMIT ? -1 : 0;
 }
 assert(cmd==0x4008550c && submitted>=4);
 if(test==OK && reaped>0) return -1;
 struct iso_urb *u=&urbs[reaped++%4];
 for(int i=0;i<16;i++){
  u->desc[i].status=test==ERRORS ? 1:0;
  u->desc[i].actual=test==OK ? 192:0;
 }
 *(struct iso_urb **)arg=u;
 return 0;
}
static void out(int fd,const void *p,int n){
 assert(fd==1);
 if(n==1){assert(status<0);status=*(const u8*)p;}
 else {assert(status==0);samples+=n;}
}
static void check(enum scenario s,int want) {
 test=s;submitted=reaped=samples=pcm_ready=0;status=-1;
 memset(urbs,0,sizeof urbs);
 pcm48();
 assert(status==want);
 assert(test!=OK || samples==16*192); // all-zero samples are still valid
}
int main(void){
 check(BUSY,2);check(ALT,7);check(FREQ,8);check(SUBMIT,9);
 check(EMPTY,12);check(ERRORS,11);check(OK,0);
 return 0;
}
