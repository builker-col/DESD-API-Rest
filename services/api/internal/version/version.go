// Package version identifica la versión de la API.
package version

// API es el commit con el que se compiló; se guarda en result_file.api_version
// con cada archivo procesado. El Dockerfile la define al construir la imagen;
// fuera de Docker queda "dev".
var API = "dev"
