import React from 'react';
import {
  Disc3,
  Maximize2,
  Pause,
  Pin,
  PinOff,
  Play,
  Radio,
  SkipBack,
  SkipForward,
} from 'lucide-react';
import type { Track } from '../types';

interface MiniPlayerProps {
  track: Track | null;
  isPlaying: boolean;
  currentTime: number;
  duration: number;
  isPinned: boolean;
  onTogglePlay: () => void;
  onNext: () => void;
  onPrev: () => void;
  onSeek: (time: number) => void;
  onTogglePin: () => void;
  onExitMini: () => void;
}

function formatTime(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '0:00';
  const m = Math.floor(sec / 60);
  const s = Math.floor(sec % 60);
  return `${m}:${s < 10 ? '0' : ''}${s}`;
}

export const MiniPlayer: React.FC<MiniPlayerProps> = ({
  track,
  isPlaying,
  currentTime,
  duration,
  isPinned,
  onTogglePlay,
  onNext,
  onPrev,
  onSeek,
  onTogglePin,
  onExitMini,
}) => {
  const isRadio = Boolean(track?.id?.startsWith('radio_'));
  const progress = duration > 0 ? Math.min(100, Math.max(0, (currentTime / duration) * 100)) : 0;

  const handleDragStart = (e: React.MouseEvent<HTMLDivElement>) => {
    if ((e.target as HTMLElement).closest('button, input, [data-no-drag]')) return;
    fetch('/api/window/drag', { method: 'POST' }).catch(() => {});
  };

  const handleSeekClick = (e: React.MouseEvent<HTMLDivElement>) => {
    if (!duration || isRadio) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const ratio = Math.min(1, Math.max(0, (e.clientX - rect.left) / rect.width));
    onSeek(ratio * duration);
  };

  return (
    <div
      onMouseDown={handleDragStart}
      className="w-screen h-screen overflow-hidden flex flex-col justify-between gap-1 p-2.5 bg-[#13111c] border border-purple-500/25 select-none cursor-grab active:cursor-grabbing"
      style={{ color: 'var(--text-primary)' }}
    >
      {/* Top Row: Mini Cover + Track Info + 2 Window Buttons */}
        <div className="flex items-center gap-2 min-w-0">
          <div className="relative w-7 h-7 rounded-lg overflow-hidden shrink-0 bg-white/[0.06] border border-white/[0.08] flex items-center justify-center">
            {track?.coverUrl ? (
              <img
                src={track.coverUrl}
                alt={track.title}
                className="w-full h-full object-cover"
              />
            ) : (
              <Disc3 className={`w-4 h-4 text-cyan-400 ${isPlaying ? 'animate-spin' : ''}`} />
            )}
          </div>

          <div className="min-w-0 flex-1 leading-tight">
            <div className="flex items-center gap-1">
              <p className="text-xs font-semibold text-white truncate">
                {track ? track.title : 'Нет активного трека'}
              </p>
              {isRadio && (
                <span className="inline-flex items-center gap-0.5 px-1 py-px rounded text-[9px] font-bold bg-rose-500/20 text-rose-300 border border-rose-500/30 shrink-0">
                  <Radio className="w-2 h-2 animate-pulse" />
                  LIVE
                </span>
              )}
            </div>
            <p className="text-[11px] text-slate-400 truncate">
              {track ? track.artist || 'Неизвестный исполнитель' : 'Выберите трек'}
            </p>
          </div>

          <div className="flex items-center gap-1 shrink-0">
            <button
              onClick={onTogglePin}
              title={isPinned ? 'Открепить поверх всех окон' : 'Закрепить поверх всех окон'}
              className={`w-7 h-7 rounded-lg flex items-center justify-center transition-all cursor-pointer active:scale-90 border ${
                isPinned
                  ? 'bg-cyan-500/20 text-cyan-300 border-cyan-500/40'
                  : 'bg-white/[0.04] text-slate-400 hover:text-white border-white/[0.08]'
              }`}
            >
              {isPinned ? <Pin className="w-3.5 h-3.5" /> : <PinOff className="w-3.5 h-3.5" />}
            </button>
            <button
              onClick={onExitMini}
              title="Вернуться в полный режим"
              className="w-7 h-7 rounded-lg flex items-center justify-center bg-white/[0.04] hover:bg-white/[0.1] text-slate-300 hover:text-white border border-white/[0.08] transition-all cursor-pointer active:scale-90"
            >
              <Maximize2 className="w-3.5 h-3.5" />
            </button>
          </div>
        </div>

        {/* Thin Progress Bar (3px) */}
        <div
          data-no-drag
          onClick={handleSeekClick}
          title={track && !isRadio ? `${formatTime(currentTime)} / ${formatTime(duration)}` : undefined}
          className={`w-full h-[3px] rounded-full bg-white/[0.1] overflow-hidden shrink-0 ${
            track && !isRadio ? 'cursor-pointer' : 'cursor-default'
          }`}
        >
          <div
            className="h-full bg-gradient-to-r from-cyan-400 to-purple-500 transition-all duration-150"
            style={{ width: `${isRadio ? 100 : progress}%` }}
          />
        </div>

        {/* Bottom Row: 3 Playback Controls */}
        <div className="flex items-center justify-center gap-3">
          <button
            onClick={onPrev}
            disabled={!track}
            title="Предыдущий трек"
            className="w-7 h-7 rounded-lg flex items-center justify-center bg-white/[0.05] hover:bg-white/[0.1] text-slate-200 disabled:opacity-40 transition-all cursor-pointer active:scale-90"
          >
            <SkipBack className="w-3.5 h-3.5" />
          </button>

          <button
            onClick={onTogglePlay}
            disabled={!track}
            title={isPlaying ? 'Пауза' : 'Воспроизвести'}
            className="w-8 h-8 rounded-xl flex items-center justify-center bg-gradient-to-r from-cyan-500 to-purple-500 text-white shadow-md shadow-cyan-500/25 hover:brightness-110 disabled:opacity-40 transition-all cursor-pointer active:scale-95"
          >
            {isPlaying ? <Pause className="w-4 h-4" /> : <Play className="w-4 h-4 ml-0.5" />}
          </button>

          <button
            onClick={onNext}
            disabled={!track}
            title="Следующий трек"
            className="w-7 h-7 rounded-lg flex items-center justify-center bg-white/[0.05] hover:bg-white/[0.1] text-slate-200 disabled:opacity-40 transition-all cursor-pointer active:scale-90"
          >
            <SkipForward className="w-3.5 h-3.5" />
          </button>
        </div>
    </div>
  );
};
