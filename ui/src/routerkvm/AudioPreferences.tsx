import { create } from "zustand";

import { CenteredSlider } from "@components/CenteredSlider";
import { SettingsItem } from "@components/SettingsItem";

type AudioPreference = { enabled: boolean; gain: number; delay: number };
const preferenceKey = "routerkvm-audio-prefs";
const initial: AudioPreference = { enabled: true, gain: 1, delay: 0 };
try {
  const saved = JSON.parse(localStorage.getItem(preferenceKey) || "null");
  if (typeof saved?.enabled === "boolean") initial.enabled = saved.enabled;
  if (Number.isFinite(saved?.gain) && saved.gain >= 0 && saved.gain <= 1) initial.gain = saved.gain;
  if (Number.isInteger(saved?.delay) && saved.delay >= 0 && saved.delay <= 200)
    initial.delay = saved.delay;
} catch {
  /* Storage is optional (e.g. private browsing). */
}

export const useAudioPrefs = create<AudioPreference>(() => initial);
export function saveAudioPreference(patch: Partial<AudioPreference>) {
  useAudioPrefs.setState(patch);
  try {
    localStorage.setItem(preferenceKey, JSON.stringify(useAudioPrefs.getState()));
  } catch {
    /* Keep the preference for this page. */
  }
}

export const usePlaybackStatus = create<{ label: string; error: boolean }>(() => ({
  label: "Waiting for video",
  error: false,
}));

export default function AudioPreferences() {
  const { gain, delay } = useAudioPrefs();
  return (
    <>
      <SettingsItem title="HDMI volume" description="Playback volume in this browser.">
        <CenteredSlider
          value={gain}
          min={0}
          center={0.5}
          max={1}
          valueText={Math.round(gain * 100) + "%"}
          onChange={value => saveAudioPreference({ gain: value })}
        />
      </SettingsItem>
      <SettingsItem
        title="Audio delay"
        description="Delay sound to match the video in this browser."
      >
        <CenteredSlider
          value={delay}
          min={0}
          center={100}
          max={200}
          valueText={delay + " ms"}
          onChange={value => saveAudioPreference({ delay: value })}
        />
      </SettingsItem>
    </>
  );
}
