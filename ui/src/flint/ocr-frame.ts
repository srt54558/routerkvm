import { create } from "zustand";

// Keep the DOM source itself, not another decoded copy of every frame.
export const useFlintOcrImage = create<{ image: HTMLImageElement | null }>(() => ({ image: null }));
