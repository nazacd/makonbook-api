// How HolliHop's names are shown in the panel.

/** "Dilbek Nematullayev" for a name typed all in capitals (or all in small letters). */
export const properName = (name: string) =>
  name === name.toUpperCase() || name === name.toLowerCase() ? name.toLowerCase().replace(/(^|[\s'-])\p{L}/gu, (x) => x.toUpperCase()) : name;

/** "Novza" for HolliHop's "NOVZA"; short names ("AP") stay as they are. */
export const branch = (name: string) => (name.length <= 3 ? name : properName(name));
