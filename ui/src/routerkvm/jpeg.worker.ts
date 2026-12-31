// Decode off the UI thread when available. Hardware acceleration is browser
// dependent, not guaranteed by WSS, Canvas or createImageBitmap.
self.onmessage = async (e: MessageEvent<ArrayBuffer>) => {
 try {
  const img = await createImageBitmap(new Blob([e.data.slice(24)], {type:"image/jpeg"}));
  self.postMessage(img, { transfer:[img] });
 } catch { self.postMessage(null); }
};
