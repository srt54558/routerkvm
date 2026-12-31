import { create } from "zustand";
export const routerKVMProfile = import.meta.env.VITE_ROUTERKVM_VIEW_ONLY === "1";
export type RouterKVMState = { transport?:string; displayFPS?:number|null; displayKbps?:number|null; paused:boolean; status:string; localFrame:boolean; fps:number|null; kbps:number|null; viewers:number; frameAge:number|null; frames:number; setPaused:(v:boolean)=>void };
export const useRouterKVMTransport = create<RouterKVMState>(set=>({paused:false,status:"connecting",localFrame:false,fps:null,kbps:null,viewers:0,frameAge:null,frames:0,setPaused:paused=>set({paused})}));
