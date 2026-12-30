import { create } from "zustand";
export const flintProfile = import.meta.env.VITE_FLINT_VIEW_ONLY === "1";
export type FlintState = { paused:boolean; status:string; localFrame:boolean; fps:number|null; kbps:number|null; viewers:number; frameAge:number|null; frames:number; setPaused:(v:boolean)=>void };
export const useFlintTransport = create<FlintState>(set=>({paused:false,status:"connecting",localFrame:false,fps:null,kbps:null,viewers:0,frameAge:null,frames:0,setPaused:paused=>set({paused})}));
