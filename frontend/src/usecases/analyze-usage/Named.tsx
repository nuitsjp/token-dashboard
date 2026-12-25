import { iconOf } from './brands';
import type { Dim } from './usage';
import styles from './Dashboard.module.css';

export function Icon({ dim, name, size = 16 }: { dim: Dim; name: string; size?: number }) {
  const icon = iconOf(dim, name);
  return icon ? <img className={styles.icon} src={icon} width={size} height={size} alt="" /> : null;
}

// The name carries the color of its bar. Names without a color are gray, like their bars.
export function Named({ dim, name, text, color, size }: { dim: Dim; name: string; text: string; color?: string; size?: number }) {
  return <><Icon dim={dim} name={name} size={size} /><span className={styles.name} style={{ color }}>{text}</span></>;
}
