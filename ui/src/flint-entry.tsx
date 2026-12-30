// The OpenWrt device profile deliberately registers only the real local login
// and HDMI console. Unsupported appliance/admin routes are not bundled or served.
import ReactDOM from "react-dom/client";
import { createBrowserRouter, RouterProvider } from "react-router";
import LoginLocalRoute from "@routes/login-local";
import FlintConsole from "@routes/flint-console";
import { checkDeviceAuth } from "@/deviceAuth";

const router = createBrowserRouter([
 {path:"/login-local", Component:LoginLocalRoute, loader:LoginLocalRoute.loader, action:LoginLocalRoute.action, HydrateFallback:()=>null},
 {path:"/", Component:FlintConsole, loader:checkDeviceAuth, HydrateFallback:()=>null},
]);
ReactDOM.createRoot(document.getElementById("root")!).render(<RouterProvider router={router}/>);
