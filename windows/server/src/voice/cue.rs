//! Short start, stop and error tones, as voice dictation tools play them.
//! The WAV data is synthesized once and kept for the process lifetime because
//! asynchronous PlaySound reads the memory after the call returns. Cues are
//! queued to one background thread: the first PlaySound initializes the audio
//! stack, which must never delay the input thread.
use std::sync::{mpsc, Mutex, OnceLock};
use windows::core::PCWSTR;
use windows::Win32::Media::Audio::{PlaySoundW, SND_ASYNC, SND_MEMORY, SND_NODEFAULT};

#[derive(Clone, Copy)]
pub enum Cue {
    Start,
    Stop,
    Error,
}

const RATE: u32 = 44_100;

/// 16-bit mono PCM WAV of consecutive notes (Hz, ms) with soft edges.
fn tones(notes: &[(f32, u32)]) -> Vec<u8> {
    let mut samples = Vec::new();
    for &(frequency, ms) in notes {
        let count = (RATE * ms / 1000) as usize;
        let edge = (RATE / 200) as usize; // 5 ms fade avoids clicks.
        for i in 0..count {
            let fade = (i.min(count - 1 - i) as f32 / edge as f32).min(1.0);
            // Exponential decay keeps the cue light, like a soft chime.
            let decay = (-3.0 * i as f32 / count as f32).exp();
            let value = (std::f32::consts::TAU * frequency * i as f32 / RATE as f32).sin();
            samples.push((value * fade * decay * 0.22 * i16::MAX as f32) as i16);
        }
    }
    let data = (samples.len() * 2) as u32;
    let mut wav = Vec::with_capacity(44 + data as usize);
    for part in [b"RIFF".as_slice(), &(36 + data).to_le_bytes(), b"WAVEfmt "] {
        wav.extend_from_slice(part);
    }
    wav.extend_from_slice(&16u32.to_le_bytes());
    wav.extend_from_slice(&1u16.to_le_bytes());
    wav.extend_from_slice(&1u16.to_le_bytes());
    wav.extend_from_slice(&RATE.to_le_bytes());
    wav.extend_from_slice(&(RATE * 2).to_le_bytes());
    wav.extend_from_slice(&2u16.to_le_bytes());
    wav.extend_from_slice(&16u16.to_le_bytes());
    wav.extend_from_slice(b"data");
    wav.extend_from_slice(&data.to_le_bytes());
    for sample in samples {
        wav.extend_from_slice(&sample.to_le_bytes());
    }
    wav
}

/// Queues a cue; returns at once.
pub fn play(cue: Cue) {
    static QUEUE: OnceLock<Mutex<mpsc::Sender<Cue>>> = OnceLock::new();
    let queue = QUEUE.get_or_init(|| {
        let (sender, cues) = mpsc::channel();
        std::thread::spawn(move || {
            for cue in cues {
                sound(cue);
            }
        });
        Mutex::new(sender)
    });
    if let Ok(sender) = queue.lock() {
        let _ = sender.send(cue);
    }
}

fn sound(cue: Cue) {
    static START: OnceLock<Vec<u8>> = OnceLock::new();
    static STOP: OnceLock<Vec<u8>> = OnceLock::new();
    static ERROR: OnceLock<Vec<u8>> = OnceLock::new();
    let sound = match cue {
        // Under 100 ms, so the cue is over before the first word is spoken.
        Cue::Start => START.get_or_init(|| tones(&[(880.0, 35), (1175.0, 55)])),
        Cue::Stop => STOP.get_or_init(|| tones(&[(1175.0, 35), (880.0, 55)])),
        Cue::Error => ERROR.get_or_init(|| tones(&[(330.0, 90), (262.0, 120)])),
    };
    // A later cue replaces an unfinished one; failures only lose the sound.
    unsafe {
        let _ = PlaySoundW(
            PCWSTR(sound.as_ptr().cast()),
            None,
            SND_MEMORY | SND_ASYNC | SND_NODEFAULT,
        );
    }
}

#[cfg(test)]
mod tests {
    #[test]
    fn cue_is_a_complete_pcm_wave() {
        let wav = super::tones(&[(784.0, 70), (1047.0, 110)]);
        assert_eq!(&wav[..4], b"RIFF");
        let data = u32::from_le_bytes(wav[40..44].try_into().unwrap()) as usize;
        assert_eq!(wav.len(), 44 + data);
        assert_eq!(
            data,
            2 * (44_100 * 70 / 1000 + 44_100 * 110 / 1000) as usize
        );
    }
}
