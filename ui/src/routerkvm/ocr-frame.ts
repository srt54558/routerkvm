import { create } from "zustand";

// Keep the DOM source itself, not another decoded copy of every frame.
export const useRouterKVMOcrImage = create<{ image: HTMLImageElement | HTMLCanvasElement | null }>(() => ({ image: null }));
