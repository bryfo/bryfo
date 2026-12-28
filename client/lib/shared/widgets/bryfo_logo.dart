import 'package:flutter_svg/flutter_svg.dart';
import 'package:material_ui/material_ui.dart';

/// Renders the Bryfo brand mark from `assets/icons/icon.svg` with a vector
/// [CustomPaint] fallback so tests and minimal asset bundles still render crisply.
class BryfoLogo extends StatelessWidget {
  const BryfoLogo({
    super.key,
    this.size = 32,
    this.useVectorFallback = false,
  });

  final double size;

  /// Forces the built-in [CustomPaint] fallback instead of loading the SVG asset.
  final bool useVectorFallback;

  static const String assetPath = 'assets/icons/icon.svg';

  @override
  Widget build(BuildContext context) {
    if (useVectorFallback) {
      return SizedBox.square(
        dimension: size,
        child: const CustomPaint(painter: _BryfoLogoFallbackPainter()),
      );
    }

    return SizedBox.square(
      dimension: size,
      child: SvgPicture.asset(
        assetPath,
        width: size,
        height: size,
        fit: BoxFit.contain,
        semanticsLabel: 'Bryfo logo',
        placeholderBuilder: (_) =>
            const CustomPaint(painter: _BryfoLogoFallbackPainter()),
        errorBuilder: (_, _, _) =>
            const CustomPaint(painter: _BryfoLogoFallbackPainter()),
      ),
    );
  }
}

class _BryfoLogoFallbackPainter extends CustomPainter {
  const _BryfoLogoFallbackPainter();

  @override
  void paint(Canvas canvas, Size size) {
    final scaleX = size.width / 512.0;
    final scaleY = size.height / 512.0;
    canvas.save();
    canvas.scale(scaleX, scaleY);

    final bgRect = RRect.fromRectAndRadius(
      const Rect.fromLTWH(24, 24, 464, 464),
      const Radius.circular(112),
    );
    final bgPaint = Paint()
      ..shader = const LinearGradient(
        begin: Alignment.topLeft,
        end: Alignment.bottomRight,
        colors: [Color(0xFF11192C), Color(0xFF080B12)],
      ).createShader(const Rect.fromLTWH(64, 32, 384, 448));
    canvas.drawRRect(bgRect, bgPaint);

    final borderPaint = Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = 4
      ..color = const Color(0xFF1E293B);
    canvas.drawRRect(bgRect, borderPaint);

    final upperFold = Path()
      ..moveTo(130, 170)
      ..lineTo(267, 110)
      ..lineTo(348, 150)
      ..cubicTo(360, 156, 366, 167, 366, 181)
      ..lineTo(366, 210)
      ..cubicTo(366, 223, 358, 234, 345, 240)
      ..lineTo(237, 256)
      ..close();
    canvas.drawPath(
      upperFold,
      Paint()
        ..shader = const LinearGradient(
          colors: [Color(0xFF1D4ED8), Color(0xFF3B82F6)],
        ).createShader(const Rect.fromLTWH(140, 130, 226, 116)),
    );

    final topWhite = Path()
      ..moveTo(130, 170)
      ..lineTo(267, 110)
      ..lineTo(352, 152)
      ..lineTo(241, 212)
      ..cubicTo(234, 215.8, 225.5, 215.5, 218.8, 211.2)
      ..close();
    canvas.drawPath(topWhite, Paint()..color = const Color(0xFFFFFFFF));

    final midWhite = Path()
      ..moveTo(237, 256)
      ..lineTo(320, 243)
      ..lineTo(368, 268)
      ..cubicTo(377, 273, 382, 282, 382, 293)
      ..lineTo(382, 324)
      ..close();
    canvas.drawPath(midWhite, Paint()..color = const Color(0xFFF8FAFC));

    final lowerFold = Path()
      ..moveTo(237, 256)
      ..lineTo(382, 324)
      ..lineTo(237, 388)
      ..close();
    canvas.drawPath(
      lowerFold,
      Paint()
        ..shader = const LinearGradient(
          colors: [Color(0xFF2563EB), Color(0xFF1D4ED8)],
        ).createShader(const Rect.fromLTWH(237, 256, 145, 132)),
    );

    final leftWhite = Path()
      ..moveTo(130, 170)
      ..lineTo(237, 256)
      ..lineTo(130, 336)
      ..close();
    canvas.drawPath(leftWhite, Paint()..color = const Color(0xFFFFFFFF));

    final leftShade = Path()
      ..moveTo(130, 336)
      ..lineTo(237, 256)
      ..lineTo(237, 388)
      ..close();
    canvas.drawPath(
      leftShade,
      Paint()
        ..shader = const LinearGradient(
          begin: Alignment.bottomLeft,
          end: Alignment.topRight,
          colors: [Color(0xFFDCE6F7), Color(0xFFF8FAFC)],
        ).createShader(const Rect.fromLTWH(130, 276, 107, 60)),
    );

    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant CustomPainter oldDelegate) => false;
}
