/* Stand-in covers. Real items use the fetched og:image, a Worker screenshot or the uploaded image.
   A save with no picture — or one still being read — gets one of eight simple abstract "feels"
   (phase 15): the model picks which one the page feels like, and the item id picks one as the
   fallback. Each is a colour field and two or three shapes, nothing illustrated. */
let uid=0;
/* FNV-1a, the same seed as web/src/lib/art.ts's seedOf, so the mockup and the app pick the same
   fallback feel and the same jitter for the same item id. */
function fnv1a(id){let h=2166136261;for(const ch of String(id)){h^=ch.charCodeAt(0);h=Math.imul(h,16777619)}return h>>>0}
function rng(seed){let s=typeof seed==='string'?fnv1a(seed):(seed>>>0);return()=>{s=(s*1664525+1013904223)>>>0;return s/4294967296}}
function rgb(h){const n=parseInt(h.slice(1),16);return[(n>>16)&255,(n>>8)&255,n&255].map(v=>v/255)}
const FEELS={ember:'Ember',tide:'Tide',moss:'Moss',dusk:'Dusk',paper:'Paper',lamp:'Lamp',storm:'Storm',clay:'Clay'};
const FEEL_LIST=['ember','tide','moss','dusk','paper','lamp','storm','clay'];
const FEEL_WHY={
  ember:'a warm low glow — cooking, craft, something saved because it glowed',
  tide:'deep teal and one calm swell — systems, technical writing, long reads',
  moss:'an even green field — nature, health, gardens, quiet reference',
  dusk:'violet into rose with one pale sun — film, music, culture, night thoughts',
  paper:'pale linen with a printed rule — essays, papers, documentation',
  lamp:'one lit thing in the dark — philosophy, focus, a single idea',
  storm:'slate and a single pale shaft — news, security, money, hard problems',
  clay:'terracotta discs — making logs, pottery, woodwork, the workshop'
};
const fallbackFeel=id=>FEEL_LIST[fnv1a(id||'x')%8];
/* The eight painted covers. A colour field, a gradient, two or three big soft shapes; the item's rng
   nudges a position and a radius so two cards of the same feel are never identical. */
function feelArt(k,W,H,r,g){
  const lin=(stops,dir='0 0 0 1')=>`<defs><linearGradient id="${g}" x1="${dir.split(' ')[0]}" y1="${dir.split(' ')[1]}" x2="${dir.split(' ')[2]}" y2="${dir.split(' ')[3]}">${stops.map(([o,c,a])=>`<stop offset="${o}" stop-color="${c}"${a!=null?` stop-opacity="${a}"`:''}/>`).join('')}</linearGradient></defs><rect width="${W}" height="${H}" fill="url(#${g})"/>`;
  const rad=(stops,id)=>`<radialGradient id="${g}${id}" cx=".5" cy=".5" r=".5">${stops.map(([o,c,a])=>`<stop offset="${o}" stop-color="${c}"${a!=null?` stop-opacity="${a}"`:''}/>`).join('')}</radialGradient>`;
  const blur=`<filter id="${g}b" x="-30%" y="-30%" width="160%" height="160%"><feGaussianBlur stdDeviation="${Math.round(H*.06)}"/></filter>`;
  if(k==='ember'){
    const cy=H*(.86+.06*r()),rx=W*(.52+.1*r());
    return blur+lin([[0,'#1b0b07'],[1,'#391309']])
      +`<defs>${rad([[0,'#ff9a4d',.55],[.55,'#c1502a',.18],[1,'#c1502a',0]],'g')}</defs>`
      +`<ellipse cx="${W*(.46+.1*r())}" cy="${cy}" rx="${rx}" ry="${H*(.44+.08*r())}" fill="url(#${g}g)"/>`
      +`<ellipse cx="${W*.5}" cy="${cy}" rx="${rx*1.15}" ry="${H*(.44+.08*r())}" fill="url(#${g}g)" filter="url(#${g}b)" opacity=".5"/>`
      +`<path d="M0 ${H*.82} H${W}" stroke="#f2b866" stroke-opacity=".16" stroke-width="1"/>`;
  }
  if(k==='tide'){
    const y=H*(.6+r()*.06),amp=H*(.05+r()*.03);
    return lin([[0,'#082529'],[1,'#0f4047']])
      +`<path d="M0 ${y} C ${W*.28} ${y-amp} ${W*.44} ${y+amp*.8} ${W*.66} ${y-amp*.5} S ${W*.92} ${y+amp*.5} ${W} ${y-amp*.3} V${H} H0Z" fill="#1d6b76" opacity=".9"/>`
      +`<path d="M0 ${y} C ${W*.28} ${y-amp} ${W*.44} ${y+amp*.8} ${W*.66} ${y-amp*.5} S ${W*.92} ${y+amp*.5} ${W} ${y-amp*.3}" fill="none" stroke="#a3eee0" stroke-opacity=".45" stroke-width="1.3"/>`
      +`<circle cx="${W*(.72+.14*r())}" cy="${H*(.24+.05*r())}" r="${H*.045}" fill="#dff5ef" opacity=".55"/>`;
  }
  if(k==='moss'){
    const cx=W*(.3+.3*r()),cy=H*(.34+.2*r()),rr=Math.max(W,H)*.42;
    return blur+`<defs>${rad([[0,'#26492e'],[.6,'#17301f'],[1,'#0c1b12']],'g')}</defs><rect width="${W}" height="${H}" fill="url(#${g}g)"/>`
      +`<circle cx="${cx}" cy="${cy}" r="${rr}" fill="#3f7048" opacity=".3" filter="url(#${g}b)"/>`
      +`<path d="M0 ${H*(.8+r()*.06)} Q ${W*.5} ${H*(.66+r()*.08)} ${W} ${H*(.8+r()*.04)}" fill="none" stroke="#7fb27d" stroke-opacity=".22" stroke-width="1.2"/>`;
  }
  if(k==='dusk'){
    const sx=W*(.58+.14*r());
    return lin([[0,'#191130'],[.56,'#43214e'],[1,'#8f3e5c']])
      +`<circle cx="${sx}" cy="${H*.56}" r="${H*(.17+.04*r())}" fill="#ffd9a0" opacity=".95"/>`
      +`<path d="M0 ${H*.72} C ${W*.25} ${H*.66} ${W*.44} ${H*.76} ${W*.68} ${H*.69} S ${W*.9} ${H*.74} ${W} ${H*.7} V${H} H0Z" fill="#180f26"/>`;
  }
  if(k==='paper'){
    const bw=W*(.36+.1*r());
    return lin([[0,'#eee8d9'],[1,'#d9d1bd']])
      +`<rect x="${W*.13}" y="${H*.2}" width="${bw}" height="${H*.045}" rx="3" fill="#2a2925"/>`
      +`<rect x="${W*.13}" y="${H*.3}" width="${W*(.22+.05*r())}" height="${H*.016}" rx="2" fill="#8b8574" opacity=".8"/>`
      +`<rect x="${W*.13}" y="${H*.66}" width="${W*.2}" height="${H*.14}" rx="4" fill="#c9a468" opacity="${(.5+.25*r()).toFixed(2)}"/>`;
  }
  if(k==='lamp'){
    const lx=W*(.32+.14*r()),ly=H*(.32+.06*r()),lr=H*(.055+.01*r());
    return lin([[0,'#061110'],[1,'#0b2424']])
      +`<defs>${rad([[0,'#ffe3ae',.65],[.4,'#f2b866',.22],[1,'#f2b866',0]],'h')}</defs>`
      +`<circle cx="${lx}" cy="${ly}" r="${lr*4.2}" fill="url(#${g}h)"/>`
      +`<circle cx="${lx}" cy="${ly}" r="${lr}" fill="#fff0cf"/>`
      +`<path d="M${lx-lr*1.4} ${H*.72} H${lx+lr*1.4}" stroke="#f2b866" stroke-opacity=".35" stroke-width="2" stroke-linecap="round"/>`
      +`<path d="M${lx-lr*.9} ${H*.79} H${lx+lr*.9}" stroke="#f2b866" stroke-opacity=".2" stroke-width="2" stroke-linecap="round"/>`;
  }
  if(k==='storm'){
    const bx=W*(.16+.1*r());
    return blur+lin([[0,'#121a28'],[1,'#28374d']])
      +`<path d="M${bx} 0 H${bx+W*.3} L${bx+W*.06} ${H} H${bx-W*.2} Z" fill="#c8d8e8" opacity=".08" filter="url(#${g}b)"/>`
      +`<path d="M${bx+W*.14} 0 H${bx+W*.22} L${bx+W*.02} ${H} H${bx-W*.06} Z" fill="#dce8f4" opacity=".07"/>`
      +`<path d="M0 ${H*.86} H${W}" stroke="#8fa6bf" stroke-opacity=".18" stroke-width="1"/>`;
  }
  /* clay */
  const cx=W*(.42+.16*r()),big=H*(.5+.08*r()),small=big*.52;
  return lin([[0,'#2c1410'],[1,'#53281a']])
    +`<circle cx="${cx}" cy="${H*1.02}" r="${big}" fill="#a04a28" opacity=".9"/>`
    +`<circle cx="${cx}" cy="${H*1.02}" r="${small}" fill="#d18d54" opacity=".85"/>`
    +`<circle cx="${cx-big*.98}" cy="${H*.98}" r="${big*.3}" fill="#7c3a20" opacity=".7"/>`;
}

function cover(it){
  const cv=it.cv,W=240,H=Math.round(W/cv.ar),r=rng(it.id),c=cv.c,g='g'+(++uid);
  if(cv.t==='art')return svg(W,H,feelArt(FEEL_LIST.includes(cv.k)?cv.k:fallbackFeel(it.id),W,H,r,g));
  const grad=`<defs><linearGradient id="${g}" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="${c[0]}"/><stop offset="1" stop-color="${c[1]}"/></linearGradient></defs><rect width="${W}" height="${H}" fill="url(#${g})"/>`;
  let b='';
  if(cv.t==='grad'){
    for(let k=0;k<4;k++)b+=`<circle cx="${r()*W}" cy="${r()*H}" r="${H*(.18+r()*.4)}" fill="${c[2]}" opacity="${.07+r()*.17}"/>`;
    b+=`<path d="M0 ${H*.74} Q ${W*.25} ${H*.6} ${W*.5} ${H*.74} T ${W} ${H*.7} V${H} H0Z" fill="#000" opacity=".22"/>`;
  }else if(cv.t==='prod'){
    b=`<defs><radialGradient id="${g}r" cx=".38" cy=".34" r=".7"><stop offset="0" stop-color="#9aa9c4"/><stop offset=".55" stop-color="#4f5a70"/><stop offset="1" stop-color="#232834"/></radialGradient></defs><ellipse cx="${W/2}" cy="${H*.86}" rx="${W*.36}" ry="${H*.06}" fill="#000" opacity=".35"/><rect x="${W*.2}" y="${H*.52}" width="${W*.6}" height="${H*.3}" rx="${W*.12}" fill="#2d323d"/><circle cx="${W/2}" cy="${H*.46}" r="${W*.24}" fill="url(#${g}r)"/>`;
  }else if(cv.t==='page'){
    b=`<rect width="${W}" height="${H}" fill="${c[0]}"/><rect x="26" y="26" width="${W-52}" height="9" fill="#2b2b2b"/><rect x="62" y="42" width="${W-124}" height="5" fill="#777"/>`;
    for(let k=0;k<17;k++)b+=`<rect x="${k%2?26:26}" y="${74+k*9.5}" width="${(W-60)/2-(k===8?18:0)}" height="3" fill="#9a968a"/><rect x="${W/2+4}" y="${74+k*9.5}" width="${(W-60)/2}" height="3" fill="#9a968a"/>`;
    b+=`<rect x="30" y="${H*.52}" width="${(W-60)/2-6}" height="${H*.18}" fill="${c[2]}" opacity=".35"/>`;
  }else if(cv.t==='map'){
    b=grad;for(let k=0;k<9;k++){b+=`<path d="M${r()*W} 0 L${r()*W} ${H}" stroke="${c[1]}" stroke-width="${2+r()*3}" opacity=".7"/><path d="M0 ${r()*H} L${W} ${r()*H}" stroke="${c[1]}" stroke-width="${2+r()*3}" opacity=".7"/>`}
    b+=`<path d="M0 ${H*.8} C ${W*.3} ${H*.5} ${W*.6} ${H*.95} ${W} ${H*.4}" stroke="#2f7088" stroke-width="12" fill="none" opacity=".75"/><circle cx="${W*.56}" cy="${H*.42}" r="18" fill="${c[2]}" opacity=".25"/><circle cx="${W*.56}" cy="${H*.42}" r="7" fill="${c[2]}"/><circle cx="${W*.56}" cy="${H*.42}" r="2.5" fill="#fff"/>`;
    return svg(W,H,b);
  }else if(cv.t==='book'){
    b=`<rect x="12" y="12" width="${W-24}" height="${H-24}" fill="none" stroke="${c[2]}" stroke-width="1" opacity=".7"/>`+cv.tt.map((t,k)=>`<text x="${W/2}" y="${H*.34+k*26}" text-anchor="middle" font-family="Newsreader,serif" font-size="${k===1?15:23}" letter-spacing="2" fill="${c[2]}">${t}</text>`).join('')+`<text x="${W/2}" y="${H-34}" text-anchor="middle" font-family="Instrument Sans,sans-serif" font-size="8" letter-spacing="2.4" fill="${c[2]}" opacity=".8">${cv.au}</text>`;
  }else if(cv.t==='poster'){
    b=`<circle cx="${W/2}" cy="${H*.4}" r="${W*.27}" fill="${c[2]}" opacity=".92"/><path d="M0 ${H*.64} L${W*.28} ${H*.5} L${W*.5} ${H*.62} L${W*.74} ${H*.46} L${W} ${H*.62} V${H} H0Z" fill="#1c0f26" opacity=".85"/>`+cv.tt.map((t,k)=>`<text x="${W/2}" y="${H*.8+k*20}" text-anchor="middle" font-family="Newsreader,serif" font-size="19" letter-spacing="4" fill="#ffe9c8">${t}</text>`).join('');
  }else if(cv.t==='wave'){
    for(let k=0;k<22;k++){const h=14+r()*H*.5*(1-Math.abs(k-11)/14);b+=`<rect x="${14+k*10}" y="${H/2-h/2}" width="5" height="${h}" rx="2.5" fill="${c[2]}" opacity="${.45+r()*.5}"/>`}
  }else if(cv.t==='tex'){
    const[R,G,B]=rgb(c[1]);
    b=`<defs><filter id="${g}f" x="0" y="0" width="100%" height="100%"><feTurbulence type="fractalNoise" baseFrequency=".035 .06" numOctaves="4" seed="7"/><feColorMatrix values="0 0 0 0 ${R} 0 0 0 0 ${G} 0 0 0 0 ${B} 0 0 0 1.7 -.45"/></filter></defs><rect width="${W}" height="${H}" fill="${c[2]}"/><rect width="${W}" height="${H}" fill="${c[0]}" opacity=".55"/><rect width="${W}" height="${H}" filter="url(#${g}f)"/>`;
    return svg(W,H,b);
  }
  return svg(W,H,(cv.t==='page'||cv.t==='prod')?b:grad+b);
}
function svg(W,H,inner){return `<svg class="cover" viewBox="0 0 ${W} ${H}" role="img" aria-label="Sample cover">${inner}</svg>`}
