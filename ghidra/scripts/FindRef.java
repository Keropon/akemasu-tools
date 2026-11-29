// FindRef.java — find references to a data address, decompile the referencing function.
// Usage: analyzeHeadless <proj> <name> -process <program> -noanalysis -scriptPath ... -postScript FindRef.java <addr> [outfile]
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.listing.*;
import ghidra.program.model.address.*;
import ghidra.program.model.symbol.*;

public class FindRef extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        long target = Long.decode(args[0]);
        String outfile = args.length > 1 ? args[1] : null;

        Address ta = toAddr(target);
        Data d = getDataAt(ta);
        if (d == null) {
            try {
                d = createAsciiString(ta);
                println("Created ascii string @" + ta);
            } catch (Exception e) {
                println("Could not create string: " + e);
            }
        }
        if (d != null) {
            println("DATA @" + ta + ": " + d.getDefaultValueRepresentation());
        } else {
            println("DATA @" + ta + ": (no data defined)");
        }

        StringBuilder sb = new StringBuilder();
        Reference[] refs = getReferencesTo(ta);
        for (Reference r : refs) {
            Address from = r.getFromAddress();
            Function f = getFunctionContaining(from);
            sb.append("REF from ").append(from);
            if (f != null) {
                sb.append(" in ").append(f.getName()).append(" @ ").append(f.getEntryPoint());
            }
            sb.append("\n");
            if (f != null) {
                DecompInterface di = new DecompInterface();
                di.openProgram(currentProgram);
                DecompileResults res = di.decompileFunction(f, 60, monitor);
                if (res.decompileCompleted()) {
                    sb.append("==== ").append(f.getName()).append(" @ ").append(f.getEntryPoint()).append(" ====\n");
                    sb.append(res.getDecompiledFunction().getC());
                    sb.append("\n");
                }
                di.dispose();
            }
        }
        String out = sb.toString();
        println(out);
        if (outfile != null) {
            java.io.File f = new java.io.File(outfile);
            java.nio.file.Files.write(f.toPath(), out.getBytes());
        }
    }
}
