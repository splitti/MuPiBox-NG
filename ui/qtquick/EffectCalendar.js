.pragma library

// Gregorian Easter, UTC day arithmetic avoids DST drift in carnival dates.
function easter(year) {
    var a=year%19,b=Math.floor(year/100),c=year%100,d=Math.floor(b/4),e=b%4
    var f=Math.floor((b+8)/25),g=Math.floor((b-f+1)/3),h=(19*a+b-d-g+15)%30
    var i=Math.floor(c/4),k=c%4,l=(32+2*e+2*i-h-k)%7,m=Math.floor((a+11*h+22*l)/451)
    var n=h+l-7*m+114
    return Date.UTC(year,Math.floor(n/31)-1,n%31+1)
}
function resolve(mode, date, seasons, birthdays) {
    if (["snow","confetti","bubbles","leaves","fireflies","fireworks","halloween","ghosts","birthday"].indexOf(mode)>=0) return mode
    if (!date || isNaN(date.getTime())) return "off"
    if (mode==="snow-december") return date.getMonth()===11 ? "snow" : "off"
    if (mode!=="auto") return "off"
    if (!Array.isArray(seasons)) seasons=["christmas","newyear","carnival","summer","autumn"]
    function enabled(key) { return seasons.indexOf(key)>=0 }
    var month=date.getMonth(),day=date.getDate()
    var key=("0"+(month+1)).slice(-2)+"-"+("0"+day).slice(-2)
    if (enabled("birthday") && Array.isArray(birthdays) && birthdays.indexOf(key)>=0) return "birthday"
    if (enabled("newyear") && ((month===11 && day===31)||(month===0 && day===1))) return "fireworks"
    if (month===9 && day>=24) {
        if (enabled("ghosts")) return "ghosts"
        if (enabled("halloween")) return "halloween"
    }
    var today=Date.UTC(date.getFullYear(),month,day)
    var toEaster=(easter(date.getFullYear())-today)/86400000
    if (enabled("carnival") && toEaster>=46 && toEaster<=52) return "confetti"
    if (enabled("christmas") && month===11) return "snow"
    if (enabled("summer") && month>=5 && month<=7) return date.getHours()>=19 || date.getHours()<6 ? "fireflies" : "bubbles"
    if (enabled("autumn") && month>=8 && month<=10) return "leaves"
    return "off"
}
