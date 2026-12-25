import { useState } from 'react';
import { initials } from '../lib/names';

/**
 * A person's photo in a 3 by 4 frame, or their initials on a neutral tile
 * when there is none or it doesn't load. `alt` empty: the name is written
 * beside it.
 */
export function PersonPhoto({ url, name, alt, className }: { url: string | null | undefined; name: string; alt: string; className?: string }) {
  const [broken, setBroken] = useState<string | null>(null);
  return (
    <span className={`emp-photo${className ? ` ${className}` : ''}`}>
      {url && broken !== url ? (
        <img src={url} alt={alt} loading="lazy" onError={() => setBroken(url)} />
      ) : (
        <span className="emp-initials" aria-hidden>
          {initials(name)}
        </span>
      )}
    </span>
  );
}
