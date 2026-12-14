// The only ECharts modules the dashboard uses: bar and line charts on the SVG renderer, with axes,
// tooltips, legends and the brush that selects a range by dragging.
import { BarChart, LineChart } from 'echarts/charts';
import { BrushComponent, GridComponent, LegendComponent, TooltipComponent } from 'echarts/components';
import { use } from 'echarts/core';
import { SVGRenderer } from 'echarts/renderers';

use([BarChart, LineChart, BrushComponent, GridComponent, LegendComponent, TooltipComponent, SVGRenderer]);
