import type { LyricLine } from '@/services/lyrics/parseLrc'
import { wordsOf } from './lyricWords'

/** Small pen drawings for words that songs are full of: a heart for love, a
 * moon for the night (Ink & Paper, see lyricLettering.ts). In the languages
 * the app speaks. Only words that hardly ever mean anything else. */

interface Drawing {
  /** In a box of 100 by 100, in the order the pen draws them. */
  strokes: string[]
  /** Lower case, without accents, and with ss for ß. */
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
      'fire fires flame flames burn burning burned hot heat heiss hitze feuer flamme flammen brennt brennen fuego llamas feu flammes fuoco fiamme',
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
  globe: {
    strokes: [
      'M50 7 C78 6 94 26 93 50 C92 76 74 93 50 93 C24 93 7 76 7 50 C7 24 26 7 51 7',
      'M50 7 C28 28 28 72 50 93 M50 7 C72 28 72 72 50 93',
      'M8 48 L93 50 M16 27 C36 34 64 34 85 27 M15 74 C36 66 64 66 86 73',
    ],
    words: 'world earth welt erde mundo tierra monde terre mondo terra',
  },
  bulb: {
    strokes: [
      'M38 70 C38 58 22 52 22 34 C22 16 36 7 50 7 C66 7 79 18 78 35 C77 52 62 58 62 70 L38 70',
      'M42 68 L40 42 L50 50 L60 42 L58 68',
      'M39 79 L61 78 M43 88 L57 87',
    ],
    words: 'light lights licht lichter luz luces lumiere lumieres luce luci',
  },
  disco: {
    strokes: [
      'M50 2 L50 18',
      'M50 18 C74 18 88 36 88 56 C88 78 72 94 50 94 C28 94 12 78 12 56 C12 36 27 18 51 18',
      'M50 18 C34 36 34 76 50 94 M50 18 C66 36 66 76 50 94',
      'M15 42 L85 42 M12 58 L88 58 M18 75 L82 75',
      'M92 10 L92 24 M85 17 L99 17',
    ],
    words: 'party parties disco club dancefloor feiern feier fiesta discoteca fete festa',
  },
  hand: {
    strokes: [
      'M30 92 C24 78 14 66 8 54 C6 47 15 44 20 51 L30 64 L26 24 C25 16 35 15 37 23 L42 50 L43 14 C43 6 53 6 54 14 L56 50 L62 19 C64 11 73 13 72 21 L68 54 L78 34 C82 27 90 31 87 39 L76 72 C73 82 70 88 68 93',
    ],
    words: 'hand hands hande mano manos mains mani',
  },
  lips: {
    strokes: [
      'M4 48 C20 38 32 24 41 24 C46 24 48 29 51 29 C54 29 57 24 62 24 C71 24 82 38 97 47 C82 68 68 78 50 78 C32 78 18 68 4 48',
      'M6 48 C24 46 36 44 43 46 C48 48 54 48 58 46 C66 44 78 46 95 47',
    ],
    words:
      'kiss kisses kissing kissed lips kuss kusse kussen lippen beso besos besar labios bisou baiser levres bacio baci baciami labbra',
  },
  key: {
    strokes: [
      'M30 30 C46 30 54 42 50 54 C46 68 26 70 16 60 C6 48 14 30 31 30',
      'M28 44 C34 44 35 53 28 54 C21 54 21 44 29 44',
      'M52 48 L94 48 L94 64 M78 48 L78 60',
    ],
    words:
      'door doors key keys lock locked unlock tur turen schlussel puerta puertas llave cle porta chiave',
  },
  cloud: {
    strokes: ['M24 74 C2 74 2 46 24 46 C26 20 60 14 68 38 C94 32 100 72 76 74 L23 74'],
    words:
      'sky skies cloud clouds heaven himmel wolke wolken cielo cielos nube nubes ciel nuage nuages nuvola nuvole',
  },
  sleep: {
    strokes: [
      'M8 62 L40 62 L8 94 L42 94',
      'M44 34 L68 34 L44 58 L70 58',
      'M74 8 L92 8 L74 26 L94 26',
    ],
    words:
      'sleep sleeping asleep dream dreams dreaming dreamed schlafen schlaf traum traume traumen sueno suenos sonar dormir reve reves dormire sogno sogni',
  },
  dice: {
    strokes: [
      'M20 14 L82 12 C87 12 89 15 89 20 L87 80 C87 86 84 88 79 88 L18 87 C13 87 11 84 11 79 L13 20 C13 16 15 14 21 14',
      'M30 32 C30 27 37 27 37 32 C37 37 30 37 30 32',
      'M64 32 C64 27 71 27 71 32 C71 37 64 37 64 32',
      'M47 50 C47 45 54 45 54 50 C54 55 47 55 47 50',
      'M30 68 C30 63 37 63 37 68 C37 73 30 73 30 68',
      'M64 68 C64 63 71 63 71 68 C71 73 64 73 64 68',
    ],
    words:
      'game games dice luck lucky spiel spiele gluck juego juegos suerte jeu jeux gioco fortuna',
  },
  spiral: {
    strokes: [
      'M50 50 C56 46 60 56 52 60 C40 64 32 50 40 38 C52 24 74 34 74 54 C74 78 44 88 26 72 C6 52 16 18 46 10 C72 4 94 22 95 48',
    ],
    words: 'crazy insane dizzy verruckt loco loca folle pazzo pazza',
  },
  speaker: {
    strokes: [
      'M22 6 L78 5 L80 94 L21 95 L22 6',
      'M50 16 C58 16 58 31 50 31 C42 31 42 16 50 16',
      'M50 44 C64 44 70 54 69 65 C68 78 58 84 49 83 C36 82 30 74 31 63 C32 52 40 44 51 44',
      'M50 58 C57 58 57 70 50 70 C43 70 43 58 50 58',
    ],
    words: 'beat beats bass sound sounds loud speaker speakers laut lauter radio',
  },
  snowflake: {
    strokes: [
      'M50 5 L50 95 M11 27 L89 73 M89 27 L11 73',
      'M39 13 L50 23 L61 13 M39 87 L50 77 L61 87',
      'M12 42 L25 36 L23 21 M88 58 L75 64 L77 79 M88 42 L75 36 L77 21 M12 58 L25 64 L23 79',
    ],
    words:
      'cold snow winter ice frozen freezing kalt kalte schnee eis frio nieve invierno hielo froid neige hiver freddo neve inverno',
  },
  angel: {
    strokes: [
      'M50 10 C66 10 70 22 50 23 C30 23 33 10 51 10',
      'M46 44 C34 24 8 26 4 42 C6 52 14 52 14 52 C12 62 22 64 24 62 C26 74 40 74 46 62 L46 44',
      'M54 44 C66 24 92 26 96 42 C94 52 86 52 86 52 C88 62 78 64 76 62 C74 74 60 74 54 62 L54 44',
    ],
    words: 'angel angels engel angeles ange anges angelo angeli',
  },
  city: {
    strokes: [
      'M3 92 L97 92',
      'M10 92 L10 48 L30 48 L30 92 M30 66 L34 66 L34 18 L46 8 L58 18 L58 92 M58 40 L78 40 L78 92 M78 62 L92 62 L92 92',
      'M17 58 L23 58 M17 70 L23 70 M43 30 L49 30 M43 46 L49 46 M43 62 L49 62 M65 52 L71 52 M65 66 L71 66',
    ],
    words: 'city cities town downtown stadt stadte ciudad ville citta',
  },
  road: {
    strokes: [
      'M4 12 L96 12',
      'M40 12 L6 94 M60 12 L94 94',
      'M50 18 L50 27 M50 38 L50 52 M50 66 L50 88',
    ],
    words:
      'road roads street streets highway strasse strassen calle calles camino rue route strada strade',
  },
  skull: {
    strokes: [
      'M34 72 C14 66 10 48 14 32 C20 12 36 6 50 6 C68 6 82 14 86 34 C89 50 84 66 66 72 L66 90 L34 90 L34 72',
      'M34 40 C42 40 44 54 35 55 C26 55 26 40 35 40 M65 40 C74 40 74 55 65 55 C56 54 57 40 66 40',
      'M50 60 L46 67 L54 67 L50 60',
      'M44 80 L44 90 M56 80 L56 90',
    ],
    words: 'dead death devil tod teufel muerte muerto diablo mort diable morte diavolo',
  },
  mountain: {
    strokes: ['M3 88 L36 22 L56 60 L68 40 L97 88 L3 88', 'M25 45 L33 53 L39 45 L48 46'],
    words: 'mountain mountains hill hills berg berge montana montanas montagne montagnes montagna',
  },
  bird: {
    strokes: [
      'M4 40 C18 26 36 28 48 50 C58 26 78 20 96 30',
      'M56 78 C62 70 70 70 76 80 C82 70 88 68 96 72',
    ],
    words:
      'bird birds wings freedom vogel flugel freiheit pajaro pajaros alas libertad oiseau oiseaux ailes liberte uccello liberta',
  },
  candy: {
    strokes: [
      'M50 8 C70 8 80 22 79 36 C78 54 64 64 49 63 C32 62 21 50 22 34 C23 18 36 8 51 8',
      'M50 36 C54 32 60 38 54 43 C46 48 36 40 40 30 C46 18 66 22 66 38',
      'M50 64 L50 97',
    ],
    words: 'sweet sugar candy honey suss susse zucker honig dulce azucar miel sucre dolce zucchero',
  },
  ring: {
    strokes: [
      'M50 36 C72 36 82 50 81 66 C80 84 66 95 49 94 C30 93 18 82 19 64 C20 48 32 36 51 36',
      'M38 10 L62 10 L72 20 L50 37 L28 20 L38 10 M28 20 L72 20',
    ],
    words:
      'marry married wedding bride heiraten hochzeit braut boda casarme anillo mariage bague matrimonio anello sposa',
  },
  plaster: {
    strokes: [
      'M14 66 L64 14 C72 6 94 26 86 36 L36 86 C28 94 6 76 14 66',
      'M32 47 L54 68 M47 31 L69 53',
      'M50 42 L51 43 M44 50 L45 51 M56 50 L57 51 M50 57 L51 58',
    ],
    words:
      'pain hurt hurts hurting wound wounds scar scars schmerz schmerzen narben dolor heridas douleur blessure dolore ferite',
  },
  stop: {
    strokes: ['M32 8 L68 8 L92 32 L92 68 L68 92 L32 92 L8 68 L8 32 L32 8', 'M26 50 L74 50'],
    words: 'stop stopp',
  },
  camera: {
    strokes: [
      'M6 30 L28 30 L36 16 L64 16 L72 30 L94 30 L94 84 L6 84 L6 30',
      'M50 38 C66 38 70 48 70 57 C69 70 60 76 49 76 C36 75 30 66 30 56 C31 45 38 38 51 38',
      'M80 40 L86 40',
    ],
    words: 'picture pictures photo photos photograph camera foto fotos kamera camara',
  },
  speech: {
    strokes: [
      'M50 10 C80 10 96 24 95 42 C94 62 74 72 48 71 C44 71 40 71 37 70 L18 90 L22 64 C10 58 5 50 6 40 C8 22 26 10 51 10',
      'M30 40 L31 41 M50 40 L51 41 M70 40 L71 41',
    ],
    words:
      'talk talking talked word words reden worte worter palabra palabras hablar hablame mots parler parole parlare parlami',
  },
  question: {
    strokes: ['M28 30 C28 10 46 5 56 8 C76 12 78 36 62 46 C52 53 50 58 50 70', 'M50 86 L51 88'],
    words: 'why question questions warum wieso frage fragen pregunta pourquoi perche domanda',
  },
  compass: {
    strokes: [
      'M50 7 C78 6 94 26 93 50 C92 76 74 93 50 93 C24 93 7 76 7 50 C7 24 26 7 51 7',
      'M66 28 L57 57 L34 72 L43 43 L66 28 M43 43 L57 57',
      'M50 13 L50 19 M50 81 L50 87 M13 50 L19 50 M81 50 L87 50',
    ],
    words: 'lost verloren verlaufen perdido perdida perdu perdue perso persa',
  },
  shoe: {
    strokes: [
      'M8 40 L30 36 C34 48 44 50 52 40 L70 56 C80 62 95 60 96 74 L96 82 L8 82 L8 40',
      'M8 71 L96 71',
      'M48 46 L42 54 M56 52 L50 60 M64 58 L58 66',
    ],
    words:
      'walk walking walked run running runnin shoe shoes sneakers laufen laufe schuhe caminar correr corre zapatos courir marcher chaussures correre camminare scarpe',
  },
  trophy: {
    strokes: [
      'M28 10 L72 10 C72 40 64 56 50 57 C36 56 28 40 28 10',
      'M28 18 L10 18 C10 34 20 42 32 42 M72 18 L90 18 C90 34 80 42 68 42',
      'M50 57 L50 78 M34 90 L66 90 L62 78 L38 78 L34 90',
    ],
    words:
      'win winner winners winning champion champions gewinnen gewinner sieger ganar campeon gagner vincere campione',
  },
  boat: {
    strokes: [
      'M8 66 L92 66 L78 90 L24 90 L8 66',
      'M48 66 L48 8 L82 56 L48 57',
      'M42 20 L18 56 L42 56 L42 20',
    ],
    words:
      'boat ship sail sailing captain schiff segel kapitan barco capitan bateau navire barca capitano',
  },
  tree: {
    strokes: [
      'M44 94 L45 66 M56 94 L55 66',
      'M50 6 C66 4 74 16 72 24 C90 28 90 52 74 56 C68 70 34 70 28 57 C8 54 10 28 28 25 C26 12 38 5 51 6',
    ],
    words:
      'tree trees forest woods baum baume wald arbol arboles bosque arbre arbres foret albero alberi bosco',
  },
  butterfly: {
    strokes: [
      'M50 30 L50 78 M50 30 L40 14 M50 30 L60 14',
      'M50 42 C40 18 8 14 8 32 C8 48 28 54 50 52 C26 54 16 70 24 82 C34 92 48 74 50 58',
      'M50 42 C60 18 92 14 92 32 C92 48 72 54 50 52 C74 54 84 70 76 82 C66 92 52 74 50 58',
    ],
    words:
      'butterfly butterflies schmetterling schmetterlinge mariposa mariposas papillon papillons farfalla farfalle',
  },
  rocket: {
    strokes: [
      'M50 4 C66 18 72 40 68 66 L32 66 C28 40 34 18 50 4',
      'M50 30 C58 30 58 44 50 44 C42 44 42 30 50 30',
      'M32 48 L16 68 L18 80 L33 66 M68 48 L84 68 L82 80 L67 66',
      'M42 72 L44 90 L50 78 L56 92 L58 72',
    ],
    words: 'rocket space astronaut rakete weltall cohete espacio fusee espace razzo spazio',
  },
  ghost: {
    strokes: [
      'M16 90 L16 44 C18 18 34 6 50 6 C68 6 82 20 84 44 L84 90 L72 78 L61 90 L50 78 L39 90 L28 78 L16 90',
      'M37 36 L37 46 M63 36 L63 46',
      'M45 58 C45 52 55 52 55 58 C55 66 45 66 45 58',
    ],
    words:
      'ghost ghosts haunted haunting geist geister gespenst fantasma fantasmas fantome fantomes fantasmi',
  },
  cat: {
    strokes: [
      'M20 40 L16 8 L38 22 C46 19 56 19 64 22 L84 8 L80 40 C90 66 74 88 50 88 C26 88 10 66 20 40',
      'M36 46 L36 54 M64 46 L64 54',
      'M46 64 L54 64 L50 69 L46 64 M50 69 C48 77 40 77 38 73 M50 69 C52 77 60 77 62 73',
      'M28 64 L4 60 M28 70 L6 76 M72 64 L96 60 M72 70 L94 76',
    ],
    words: 'cat cats kitty kitten katze katzen gato gata gatto gatta',
  },
  cup: {
    strokes: [
      'M14 38 L72 38 L68 80 C67 88 62 91 56 91 L32 91 C24 91 20 88 19 80 L14 38',
      'M71 46 C92 42 94 70 69 70',
      'M30 28 C24 20 36 16 30 6 M44 28 C38 20 50 16 44 6 M58 28 C52 20 64 16 58 6',
    ],
    words: 'coffee tea morning breakfast kaffee tee fruhstuck cafe desayuno matin mattina caffe',
  },
  infinity: {
    strokes: ['M50 50 C38 30 8 24 6 50 C8 76 38 70 50 50 C62 30 92 24 94 50 C92 76 62 70 50 50'],
    words:
      'forever always eternity endless immer ewig ewigkeit unendlich siempre eterno toujours eternite sempre',
  },
  friends: {
    strokes: [
      'M28 10 C38 10 38 28 28 28 C18 28 18 10 29 10 M28 28 L28 62 L16 92 M28 62 L40 92 M28 40 L8 54',
      'M72 10 C82 10 82 28 72 28 C62 28 62 10 73 10 M72 28 L72 62 L60 92 M72 62 L84 92 M72 40 L92 54',
      'M28 40 L50 54 L72 40',
    ],
    words:
      'friend friends together freund freunde freundin zusammen gemeinsam amigo amigos amiga amigas juntos ami amis ensemble amico amici insieme',
  },
}

/** A drawing's strokes, which stand for the drawing itself too. */
export type Strokes = readonly string[]

const byWord = new Map<string, Strokes>(
  Object.values(DRAWINGS).flatMap(({ words, strokes }) =>
    words.split(' ').map((word) => [word, strokes] as const),
  ),
)

/** What to draw for a word, as SVG paths in a box of 100 by 100; null for
 * most. */
export function drawingFor(word: string): Strokes | null {
  const plain = word
    .toLowerCase()
    .replace(/œ/g, 'oe')
    .replace(/ß/g, 'ss')
    .normalize('NFD')
    // What an article or a "'s" hangs on by.
    .replace(/^[\p{L}\p{M}]{1,2}['’]/u, '')
    .replace(/['’][\p{L}\p{M}]{1,2}[^\p{L}]*$/u, '')
    .replace(/[^\p{L}]+/gu, '')
  return byWord.get(plain) ?? null
}

const MOST_IN_A_LINE = 2
// Lines until the same drawing comes again.
const SAME_AGAIN_AFTER = 8

const planned = new WeakMap<readonly LyricLine[], ReadonlySet<Strokes>[]>()

/** What to draw in each line of a song. Not all there is a drawing for: a
 * line after one with a drawing has none, and a word sung over and over is
 * not drawn every time. */
export function songDrawings(lines: readonly LyricLine[]): ReadonlySet<Strokes>[] {
  const before = planned.get(lines)
  if (before) return before
  const lastDrawn = new Map<Strokes, number>()
  let sung = 0
  let rested = true
  const plan = lines.map(({ text }) => {
    const chosen = new Set<Strokes>()
    if (!text) return chosen
    sung++
    if (rested) {
      for (const word of wordsOf(text)) {
        const drawing = drawingFor(word)
        if (!drawing || chosen.size >= MOST_IN_A_LINE) continue
        if (sung - (lastDrawn.get(drawing) ?? -Infinity) >= SAME_AGAIN_AFTER) chosen.add(drawing)
      }
      for (const drawing of chosen) lastDrawn.set(drawing, sung)
    }
    rested = chosen.size === 0
    return chosen
  })
  planned.set(lines, plan)
  return plan
}
