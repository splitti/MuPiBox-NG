package server

import (
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "io"
    "net/http"
    "time"

    "mupibox/internal/pluginapps"
)

// No hardware IDs are collected: the box generates a random opt-in identity.
// Fixed HTTPS destinations, no client-supplied URL, no automatic transmission.
const communityRatingsURL = "https://stat.mupibox.de/api/v1/ratings.php"
const communityRatingsEraseURL = "https://stat.mupibox.de/api/v1/ratings-erase.php"
type ratingTransport interface { Do(*http.Request) (*http.Response, error) }
var ratingClient ratingTransport = &http.Client{Timeout:5*time.Second}

type ratingCounts struct { Counts map[string]int `json:"counts"` }
type ratingResult struct {
    AppID string `json:"app_id"`
    Count int `json:"count"`
    Liked bool `json:"liked"`
}

func ratingRemote(ctx context.Context, method,url string,payload any,dest any) error {
    var body io.Reader
    if payload!=nil {
        encoded,err:=json.Marshal(payload);if err!=nil{return err}
        body=bytes.NewReader(encoded)
    }
    req,err:=http.NewRequestWithContext(ctx,method,url,body);if err!=nil{return err}
    req.Header.Set("Accept","application/json")
    if payload!=nil {req.Header.Set("Content-Type","application/json")}
    response,err:=ratingClient.Do(req)
    if err!=nil{return fmt.Errorf("ratings unavailable: %w",err)}
    defer response.Body.Close()
    if response.StatusCode<200||response.StatusCode>=300{return fmt.Errorf("rating service returned HTTP %d",response.StatusCode)}
    if dest==nil {return nil}
    data,err:=io.ReadAll(io.LimitReader(response.Body,128*1024+1))
    if err!=nil{return err}
    if len(data)>128*1024{return errors.New("ratings response too large")}
    return json.Unmarshal(data,dest)
}

func (a *API) registerPluginRatingRoutes(mux *http.ServeMux, catalogService *pluginapps.CatalogService) {
    themeCatalog:=newCommunityThemeCatalogService()
    mux.HandleFunc("GET /api/admin/plugin-apps/catalog/ratings",func(w http.ResponseWriter,r *http.Request){
        if !a.requireAdminProtected(w,r){return}
        w.Header().Set("Cache-Control","no-store")
        var aggregate ratingCounts
        if err:=ratingRemote(r.Context(),"GET",communityRatingsURL,nil,&aggregate);err!=nil{
            problem(w,502,errors.New("online rating service unavailable"));return
        }
        if aggregate.Counts==nil{aggregate.Counts=map[string]int{}}
        for id,n:=range aggregate.Counts {
            if !pluginapps.CheckID(id)||n<0 {problem(w,502,errors.New("invalid rating response"));return}
        }
        votes,err:=a.Store.LoadGlobalCatalogRatings()
        if err!=nil{problem(w,500,err);return}
        jsonResponse(w,200,map[string]any{"counts":aggregate.Counts,"likes":votes})
    })
    mux.HandleFunc("POST /api/admin/plugin-apps/catalog/{id}/rating",func(w http.ResponseWriter,r *http.Request){
        if !a.requireAdminProtected(w,r){return}
        w.Header().Set("Cache-Control","no-store")
        id:=r.PathValue("id")
        if !pluginapps.CheckID(id) {problem(w,400,errors.New("invalid app ID"));return}
        var input struct {
            Liked *bool `json:"liked"`
            AcceptProcessing bool `json:"accept_processing"`
        }
        dec:=json.NewDecoder(io.LimitReader(r.Body,513))
        dec.DisallowUnknownFields()
        if err:=dec.Decode(&input);err!=nil||input.Liked==nil||!input.AcceptProcessing{
            problem(w,400,errors.New("explicit rating confirmation required"));return
        }
        var extra any
        if err:=dec.Decode(&extra);err!=io.EOF {
            problem(w,400,errors.New("invalid rating JSON"));return
        }
        official,err:=catalogService.Fetch(r.Context())
        if err!=nil{problem(w,502,errors.New("official catalog unavailable"));return}
        if _,ok:=official.Find(id);!ok {
            // Themes are rated like apps; their IDs do not overlap.
            themes,err:=themeCatalog.Fetch(r.Context())
            if err!=nil{problem(w,502,errors.New("official catalog unavailable"));return}
            if _,ok:=themes.Find(id);!ok {problem(w,404,errors.New("not in an official catalog"));return}
        }

        // Only an explicit click can create or transfer the random box token.
        token,err:=a.Store.GetOrCreateGlobalRatingToken()
        if err!=nil{problem(w,500,errors.New("could not store rating identity"));return}
        payload:=map[string]any{"app_id":id,"token":token,"liked":*input.Liked,"accept_processing":true}
        var result ratingResult
        if err:=ratingRemote(r.Context(),"POST",communityRatingsURL,payload,&result);err!=nil{
            problem(w,502,errors.New("online rating service unavailable"));return
        }
        if result.AppID!=id||result.Liked!=*input.Liked||result.Count<0{
            problem(w,502,errors.New("invalid rating server response"));return
        }
        votes,err:=a.Store.SetGlobalCatalogRating(id,*input.Liked)
        if err!=nil{problem(w,500,err);return}
        jsonResponse(w,200,map[string]any{"app_id":id,"count":result.Count,"liked":result.Liked,"likes":votes})
    })
    mux.HandleFunc("POST /api/admin/plugin-apps/catalog/ratings/erase",func(w http.ResponseWriter,r *http.Request){
        if !a.requireAdminProtected(w,r){return}
        w.Header().Set("Cache-Control","no-store")
        var body struct { ConfirmDelete bool `json:"confirm_delete"` }
        dec:=json.NewDecoder(io.LimitReader(r.Body,129))
        dec.DisallowUnknownFields()
        if err:=dec.Decode(&body);err!=nil||!body.ConfirmDelete{
            problem(w,400,errors.New("explicit erasure confirmation required"));return
        }
        var extra any
        if err:=dec.Decode(&extra);err!=io.EOF {problem(w,400,errors.New("invalid deletion JSON"));return}
        token,exists,err:=a.Store.GetGlobalRatingToken()
        if err!=nil{problem(w,500,err);return}
        if exists {
            if err:=ratingRemote(r.Context(),"POST",communityRatingsEraseURL,
                map[string]any{"token":token,"confirm_delete":true},nil);err!=nil{
                problem(w,502,errors.New("rating erasure service unavailable"));return
            }
        }
        if err:=a.Store.ClearGlobalCatalogRatings();err!=nil{problem(w,500,err);return}
        jsonResponse(w,200,map[string]any{"likes":map[string]bool{}})
    })
}
