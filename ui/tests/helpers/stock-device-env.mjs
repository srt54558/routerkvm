// Rolldown fixtures don't run through Vite. Model the actual stock device build
// explicitly: RouterKVM's HTTPS, WebSocket and USB bridge adapters are not in use.
export const stockDeviceDefine = {
  "process.env.NODE_ENV": '"production"',
  "import.meta.env": '{ "MODE": "device", "VITE_ROUTERKVM_VIEW_ONLY": "0" }',
  "import.meta.hot": "undefined",
};
