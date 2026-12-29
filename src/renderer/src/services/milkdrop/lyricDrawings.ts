/** Small pen drawings for words that songs are full of: a heart for love, a
 * moon for the night (Ink & Paper, see lyricLettering.ts). In the languages
 * the app speaks. Only words that hardly ever mean anything else. */

interface Drawing {
  /** In a box of 100 by 100, in the order the pen draws them. */
  strokes: string[]
  /** Lower case and without accents. */
  words: string
}

const DRAWINGS: Record<string, Drawing> = {
  heart: {
    strokes: [
      'M50 88 C20 66 6 48 8 30 C10 12 36 6 50 30 C62 6 90 10 92 31 C93 50 78 68 49 90',
      'M24 30 C25 24 29 21 34 21',
    ],
    words:
      'love loves loved lover lovers loving heart hearts liebe lieben liebst geliebt verliebt herz herzen amor corazon enamorado amour amoureux coeur amore cuore innamorato',
  },
  brokenHeart: {
    strokes: [
      'M50 88 C20 66 6 48 8 30 C10 12 36 6 50 30 C62 6 90 10 92 31 C93 50 78 68 49 90',
      'M50 30 L41 44 L57 55 L44 68 L51 87',
    ],
    words: 'heartbreak heartbreaks heartbreaker heartbroken herzschmerz liebeskummer',
  },
  star: {
    strokes: ['M50 6 L64 40 L96 41 L70 61 L82 94 L50 74 L19 95 L30 61 L5 41 L38 39 L51 7'],
    words:
      'star stars superstar stern sterne sternen estrella estrellas etoile etoiles stella stelle',
  },
  moon: {
    strokes: [
      'M62 8 C28 10 10 38 18 64 C26 90 60 100 84 78 C56 80 36 54 62 8',
      'M80 22 L80 36 M73 29 L87 29',
      'M92 50 L92 58 M88 54 L96 54',
    ],
    words:
      'night nights tonight midnight moon moonlight nacht nachte heutnacht mitternacht mond luna noche noches medianoche lune nuit nuits notte stanotte mezzanotte',
  },
  sun: {
    strokes: [
      'M50 30 C64 29 72 40 70 52 C68 66 56 72 46 69 C32 66 27 54 31 43 C34 34 42 30 51 30',
      'M50 20 L50 5 M71 29 L82 17 M80 50 L96 50 M71 71 L83 83 M50 80 L50 95 M29 71 L17 83 M20 50 L4 50 M29 29 L18 18',
    ],
    words:
      'sun sunshine sunlight summer sonne sonnenschein sommer sol verano soleil ete sole estate',
  },
  rain: {
    strokes: [
      'M24 56 C6 56 6 34 24 34 C26 12 58 8 64 28 C86 22 96 54 74 56 L23 56',
      'M30 66 L24 82 M48 66 L42 86 M66 66 L60 82',
    ],
    words:
      'rain raining rainy regen regnet lluvia llueve pluie pleut pioggia piove storm sturm tormenta',
  },
  fire: {
    strokes: [
      'M48 94 C18 92 14 62 30 44 C32 54 38 56 40 54 C36 34 46 16 60 6 C58 26 84 40 82 66 C80 86 66 95 47 94',
      'M50 92 C36 84 42 70 52 60 C54 70 66 74 58 90',
    ],
    words:
      'fire fires flame flames burn burning burned feuer flamme flammen brennt brennen fuego llamas feu flammes fuoco fiamme',
  },
  phone: {
    strokes: [
      'M32 8 L70 10 C74 10 76 13 76 17 L72 88 C72 92 69 94 65 94 L30 91 C26 91 24 88 24 84 L28 12 C28 9 30 8 33 8',
      'M33 20 L69 22 L66 76 L30 74 L33 20',
      'M46 84 L50 84',
    ],
    words: 'phone telephone telefon handy telefono telefone call calling anrufen',
  },
  eye: {
    strokes: [
      'M4 52 C24 22 74 20 96 50 C74 80 26 82 4 52',
      'M50 34 C62 34 68 44 66 54 C64 66 48 70 39 62 C30 52 36 34 51 34',
      'M50 46 L54 50',
      'M22 26 L16 16 M40 18 L37 7 M60 18 L63 7 M78 26 L85 16',
    ],
    words: 'eye eyes auge augen ojo ojos oeil yeux occhio occhi',
  },
  crown: {
    strokes: ['M12 82 L6 30 L30 54 L50 16 L68 54 L95 28 L88 82 L12 83', 'M14 92 L87 92'],
    words:
      'king kings queen queens crown konig konigin krone rey reina corona roi reine couronne regina',
  },
  house: {
    strokes: ['M6 52 L50 12 L95 50', 'M18 44 L20 90 L82 90 L82 42', 'M42 90 L42 62 L59 62 L59 90'],
    words: 'home house haus hause zuhause daheim casa hogar maison',
  },
  note: {
    strokes: [
      'M34 78 C32 90 10 92 11 80 C12 70 32 66 34 78 L32 20 L84 10 L86 68',
      'M86 68 C85 80 62 83 63 71 C64 60 84 57 86 68',
      'M33 34 L84 24',
    ],
    words:
      'music song songs melody dance dancing musik lied lieder melodie tanz tanzen musica cancion baila bailar bailando musique chanson danse danser canzone ballare ballo',
  },
  flower: {
    strokes: [
      'M50 34 C44 12 64 10 58 32 C78 20 86 38 62 42 C82 56 64 70 54 50 C50 72 30 62 44 46 C22 46 28 24 47 36',
      'M52 56 C54 70 52 82 50 96',
      'M51 80 C60 66 74 68 76 72 C68 82 58 84 51 81',
    ],
    words:
      'flower flowers rose roses blume blumen rosen flor flores rosa rosas fleur fleurs fiore fiori',
  },
  car: {
    strokes: [
      'M8 66 C6 50 14 48 26 46 L38 28 L66 28 L80 46 C94 48 96 56 94 67 L8 67',
      'M28 58 C38 58 40 76 28 77 C17 77 18 58 29 58 M73 58 C83 58 85 76 73 77 C62 77 63 58 74 58',
      'M52 29 L52 46 M30 46 L76 46',
    ],
    words: 'car cars drive driving driver auto autos fahren fahr coche carro voiture macchina',
  },
  money: {
    strokes: [
      'M4 26 L95 24 L96 74 L5 76 L4 26',
      'M58 40 C50 34 40 40 45 47 C50 52 60 50 58 58 C54 66 44 62 41 58',
      'M50 32 L50 68',
      'M14 36 L20 36 M80 64 L86 64',
    ],
    words: 'money cash dollar dollars geld kohle dinero plata argent soldi rich reich',
  },
  plane: {
    strokes: ['M4 48 L95 8 L62 90 L44 60 L4 48', 'M95 8 L44 60 L46 86 L56 74'],
    words:
      'fly flying plane airplane fliegen flieg fliege flugzeug volar volando avion voler volare aereo',
  },
  waves: {
    strokes: [
      'M4 34 C14 18 24 20 30 32 C36 44 46 42 52 32 C58 20 70 20 76 32 C82 42 90 40 96 32',
      'M4 56 C14 40 24 42 30 54 C36 66 46 64 52 54 C58 42 70 42 76 54 C82 64 90 62 96 54',
      'M4 78 C14 62 24 64 30 76 C36 88 46 86 52 76 C58 64 70 64 76 76 C82 86 90 84 96 76',
    ],
    words:
      'ocean sea water waves river meer wasser wellen fluss mar agua olas oceano mer eau vagues mare acqua onde',
  },
  clock: {
    strokes: [
      'M50 7 C78 6 95 28 93 52 C91 78 70 94 48 93 C22 92 6 72 8 48 C10 24 28 8 51 7',
      'M50 26 L50 52 L69 62',
    ],
    words: 'time times clock hours zeit uhr stunden tiempo reloj temps heure heures tempo orologio',
  },
  lightning: {
    strokes: ['M60 4 L22 54 L47 54 L34 96 L80 38 L54 39 L61 4'],
    words:
      'lightning thunder electric blitz donner gewitter rayo trueno eclair foudre tonnerre fulmine',
  },
  glass: {
    strokes: [
      'M24 8 C22 40 34 56 50 57 C67 56 78 40 76 8 L24 8',
      'M50 57 L50 90 M30 92 L70 91',
      'M26 28 C38 34 60 22 75 28',
    ],
    words:
      'drink drinks drinking drunk wine champagne trinken betrunken wein sekt vino copa champan vin verre champagner bere',
  },
  smile: {
    strokes: [
      'M50 7 C78 6 95 28 93 52 C91 78 70 94 48 93 C22 92 6 72 8 48 C10 24 28 8 51 7',
      'M35 34 L35 44 M65 33 L65 43',
      'M28 60 C38 80 62 80 73 58',
    ],
    words:
      'smile smiling happy lacheln glucklich sonrisa feliz felices sourire heureux sorriso felice',
  },
  tear: {
    strokes: [
      'M38 8 C46 34 64 46 60 66 C56 86 24 86 20 66 C18 48 32 36 38 8',
      'M78 40 C82 54 92 60 89 70 C86 80 70 80 69 70 C68 60 76 54 78 40',
      'M30 66 C31 72 35 75 39 75',
    ],
    words:
      'cry cries crying cried tear tears weinen weine weint trane tranen llorar lloro lagrimas pleurer pleure larmes piangere lacrime',
  },
  diamond: {
    strokes: [
      'M26 16 L74 15 L95 40 L50 92 L5 40 L26 16',
      'M5 40 L95 40 M50 92 L33 40 L42 16 M50 92 L67 40 L58 15',
    ],
    words: 'diamond diamonds diamant diamanten diamante diamantes diamants diamanti',
  },
}

const byWord = new Map(
  Object.values(DRAWINGS).flatMap(({ words, strokes }) =>
    words.split(' ').map((word) => [word, strokes] as const),
  ),
)

/** What to draw for a word, as SVG paths in a box of 100 by 100; null for
 * most. */
export function drawingFor(word: string): string[] | null {
  const plain = word
    .toLowerCase()
    .replace(/œ/g, 'oe')
    .normalize('NFD')
    // What an article or a "'s" hangs on by.
    .replace(/^[\p{L}\p{M}]{1,2}['’]/u, '')
    .replace(/['’][\p{L}\p{M}]{1,2}[^\p{L}]*$/u, '')
    .replace(/[^\p{L}]+/gu, '')
  return byWord.get(plain) ?? null
}
