// Find xrefs to 0x6780 in bank 2 (the 224-entry table) via Ghidra's analysis.
import ghidra.app.script.GhidraScript;
import ghidra.program.model.address.Address;

public class Find6780 extends GhidraScript {
    @Override
    public void run() throws Exception {
        var fm = currentProgram.getFunctionManager();
        // bank 2 = overlay space "rom2" in GhidraBoy layout
        var space = currentProgram.getAddressFactory().getAddressSpace("rom2");
        if (space == null) { println("NO rom2 space"); return; }
        var target = space.getAddress(0x6780);
        var refs = currentProgram.getReferenceManager().getReferencesTo(target);
        int n = 0;
        for (var r : refs) {
            n++;
            println("REF from " + r.getFromAddress() + " type=" + r.getReferenceType());
            var f = fm.getFunctionContaining(r.getFromAddress());
            if (f != null) println("   in fn " + f.getName() + " @ " + f.getEntryPoint());
        }
        println("TOTAL refs to rom2:6780: " + n);
        // also scan bank2 code for the constant 0x6780 operands
        int found = 0;
        var mem = currentProgram.getMemory();
        var block = mem.getBlock("rom2");
        var start = block.getStart();
        var end = block.getEnd();
        var listing = currentProgram.getListing();
        var instIter = listing.getInstructions(start, true);
        while (instIter.hasNext() && found < 20) {
            var ins = instIter.next();
            for (int i = 0; i < ins.getNumOperands(); i++) {
                var op = ins.getDefaultOperandRepresentation(i);
                if (op.contains("6780") || op.contains("6770") || op.contains("6790") || op.contains("67")) {
                    println(ins.getAddress() + "  " + ins + "   [op" + i + "=" + op + "]");
                    found++;
                }
            }
        }
        println("operand hits: " + found);
    }
}
