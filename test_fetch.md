# Reporte de fetch a https://api-colombia.com/api/v1/NativeCommunity

## Resumen general
- **Total de comunidades:** 57  
- **Comunidades con imágenes:** 7 (IDs 2, 16, 27, 33, 47, 49, 51)  
- **Idiomas más frecuentes:** Español, y diversos idiomas indígenas (Achagua, Piapoco, Guahíbo, Andoque, Ikün, Awá pit, etc.)

## Estadísticas rápidas
| Métrica | Valor |
|---------|-------|
| Comunidades con descripción completa | 57 |
| Comunidades sin idioma registrado | 2 (IDs 4 y 8) |
| Comunidades con reservas indígenas registradas | 0 |
| Comunidades con imágenes disponibles | 7 |

## Ejemplos destacados
| ID | Nombre | Idioma(s) | Breve descripción |
|----|--------|-----------|-------------------|
| 1 | **Achagua Piapoco** | Achagua, Piapoco, Castellano | Pueblo que habitó la cuenca de los ríos Casanare, Meta y Apure; comunidades actuales en Humapo y El Turpial. |
| 2 | **Amorua** | Guahíbo (familia lingüística) | Habita en los ríos Orinoco y Meta, especialmente en el resguardo de Caño Mochuelo (Casanare). |
| 16 | **Embera** | Emberá | Pueblo del Pacífico colombiano con ~350 000 personas (2020); imágenes disponibles. |
| 27 | **Inga** | Quichua inga, Quechua IIB | Grupo quechua en Putumayo y norte de Nariño; imágenes disponibles. |
| 31 | **Kogui** | Kogui | Uno de los cuatro grupos étnicos de la Sierra Nevada de Santa Marta; imágenes disponibles. |
| 47 | **Tucano** | Tucano | Grupo étnico de la selva del Vaupés y Amazonas (Colombia/Brasil); imágenes disponibles. |
| 51 | **Wayúu** | Wayúu, Español | Pueblo de la Península de la Guajira (Colombia/Venezuela) con más de 600 000 personas. |

## Observaciones
- La mayoría de las comunidades están descritas con información sobre su ubicación geográfica, idioma y, en algunos casos, datos demográficos.
- Sólo 7 de 57 comunidades tienen imágenes asociadas, todas almacenadas en el bucket de Azure de la API.
- No se reportaron reservas indígenas específicas; la mayoría de los registros indican `null` en ese campo.
- La diversidad lingüística es amplia, reflejando la riqueza cultural de los pueblos indígenas de Colombia.

*Este reporte se generó a partir del resultado del endpoint `/api/v1/NativeCommunity`.*