import {create} from "zustand";
type Pref={gain:number;delay:number};
const defaults:Pref={gain:1,delay:0};
function initial():Pref{try{const p=JSON.parse(localStorage.getItem("routerkvm-audio-prefs")||"null");if(p&&Number.isFinite(p.gain)&&p.gain>=0&&p.gain<=1&&Number.isInteger(p.delay)&&p.delay>=0&&p.delay<=200)return {gain:p.gain,delay:p.delay}}catch{/* optional local preference */}return defaults}
export const useAudioPrefs=create<Pref>(()=>initial());
function save(p:Partial<Pref>){const q={...useAudioPrefs.getState(),...p};useAudioPrefs.setState(q);try{localStorage.setItem("routerkvm-audio-prefs",JSON.stringify(q))}catch{/* optional */}}
export default function AudioPreferences(){const {gain,delay}=useAudioPrefs();return <details className="p-2"><summary>HDMI audio playback</summary><p>Audio is muted until you select Listen on the console. These controls affect only this browser, not the capture card.</p>
<label>Volume {Math.round(gain*100)}% <input type="range" min="0" max="100" value={Math.round(gain*100)} onChange={e=>save({gain:Number(e.target.value)/100})}/></label>
<label>Extra audio delay {delay} ms <input type="range" min="0" max="200" step="5" value={delay} onChange={e=>save({delay:Number(e.target.value)})}/></label></details>}
